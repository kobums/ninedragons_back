package server

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"time"

	"github.com/google/uuid"
)

// nbRoom 게임(순수 상태)과 자리별 연결의 매핑
type nbRoom struct {
	Game    *NBGame
	Clients map[NBSide]*NBClient

	// ---- 재대결 창 (게임 종료 후) ----
	Rematch      map[NBSide]bool
	CleanupTimer *rematchTimer

	// Code 사설 방 초대 코드 (공용 매칭은 "")
	Code string
}

type NBHub struct {
	// 등록된 클라이언트
	clients map[*NBClient]bool

	// 진행/대기 중인 방 (gameID → room)
	rooms map[string]*nbRoom

	// 상대를 기다리는 방
	waitingRoom *nbRoom

	// 사설 방 (초대 코드 → 방). 시작한 뒤에도 코드를 쥐고 있고, 방이 없어지거나 판이 끝난 뒤 같은 코드로 새 방이 열리면 놓는다
	privateRooms map[string]*nbRoom

	// 클라이언트 등록
	register chan *NBClient

	// 클라이언트 등록 해제
	unregister chan *NBClient

	// 게임 메시지
	gameMessage chan NBGameMessage

	// 재대결 창 만료 알림 (gameID)
	roomExpired chan string

	// 연습봇의 비밀 숫자를 뽑는 난수 (허브 고루틴 전용)
	rng *rand.Rand

	// 세션·유예 타이머 장부 (sessions/grace/graceExpired 필드 승격)
	sessionManager[*NBClient]
}

type NBGameMessage struct {
	Client  *NBClient
	Message NBMessage
}

func NewNBHub() *NBHub {
	return &NBHub{
		register:       make(chan *NBClient),
		unregister:     make(chan *NBClient),
		clients:        make(map[*NBClient]bool),
		rooms:          make(map[string]*nbRoom),
		privateRooms:   make(map[string]*nbRoom),
		gameMessage:    make(chan NBGameMessage),
		roomExpired:    make(chan string, 8),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
		sessionManager: newSessionManager[*NBClient](),
	}
}

func (h *NBHub) Run() {
	for {
		select {
		case client := <-h.register:
			h.clients[client] = true
			log.Printf("[NB] Client registered: %s", client.ID)

		case client := <-h.unregister:
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				if client.Connected {
					client.Connected = false
					close(client.Send)
				}
				h.handleDisconnect(client)
				log.Printf("[NB] Client unregistered: %s", client.ID)
			}

		case sessionID := <-h.graceExpired:
			h.handleGraceExpired(sessionID)

		case gameID := <-h.roomExpired:
			h.handleRoomExpired(gameID)

		case message := <-h.gameMessage:
			h.handleGameMessage(message)
		}
	}
}

func (h *NBHub) handleGameMessage(gm NBGameMessage) {
	switch gm.Message.Type {
	case NBMsgJoinGame:
		h.handleJoinGame(gm.Client, gm.Message)
	case NBMsgRejoinGame:
		h.handleRejoin(gm.Client, gm.Message)
	case NBMsgSetSecret:
		h.handleSetSecret(gm.Client, gm.Message)
	case NBMsgGuess:
		h.handleGuess(gm.Client, gm.Message)
	case NBMsgRematch:
		h.handleRematch(gm.Client)
	}
}

// ==================== 입장 / 매치메이킹 ====================

func (h *NBHub) handleJoinGame(client *NBClient, msg NBMessage) {
	// 버튼 연타 등으로 같은 연결이 두 번 입장하는 것을 막는다
	if client.SessionID != "" {
		return
	}

	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload NBJoinGamePayload
	json.Unmarshal(payloadBytes, &payload)
	// 초기 게임군은 playerName, 이후 게임군은 name — 양쪽 표기를 받는다
	payload.PlayerName = resolveJoinName(payloadBytes, payload.PlayerName)

	// 방 코드가 있으면 그 사설 방으로, 없으면 공용 매칭으로 간다 (봇전은 방을 쓰지 않는다)
	code, validCode := resolveRoomCode(payload.Room, h.privateRooms)
	if !payload.VsBot && !validCode {
		h.sendError(client, roomCodeInvalidMsg)
		return
	}
	if room := h.privateRooms[code]; !payload.VsBot && room != nil && room.Game.Ready && room.CleanupTimer == nil {
		h.sendError(client, roomFullMsg)
		return
	}

	client.Name = payload.PlayerName
	client.SessionID = uuid.New().String()
	h.sessions[client.SessionID] = client

	// 혼자 연습: 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 먼저 앉아 first)
	if payload.VsBot {
		game := NewNBGame(uuid.New().String())
		botRoom := &nbRoom{Game: game, Clients: map[NBSide]*NBClient{}}
		h.rooms[game.ID] = botRoom

		side, err := game.AddPlayer(client.Name)
		if err != nil {
			h.sendError(client, err.Error())
			return
		}
		client.GameID = game.ID
		client.Side = side
		botRoom.Clients[side] = client

		log.Printf("[숫자야구][입장] game=%s | %s=%s 봇전 시작",
			game.ID, nbSideLabel(side), displayName(client.Name))

		h.sendToClient(client, NBMessage{
			Type: NBMsgPlayerJoined,
			Payload: map[string]interface{}{
				"yourSide":  side,
				"gameId":    game.ID,
				"sessionId": client.SessionID,
			},
		})
		h.broadcastJoined(botRoom, side, client.Name)

		h.spawnBot(botRoom)
		h.startGame(botRoom)
		return
	}

	room := h.roomForJoin(code)

	side, err := room.Game.AddPlayer(client.Name)
	if err != nil {
		h.sendError(client, err.Error())
		return
	}
	client.GameID = room.Game.ID
	client.Side = side
	room.Clients[side] = client

	log.Printf("[숫자야구][입장] game=%s | %s=%s 게임 입장 (%d/2)",
		room.Game.ID, nbSideLabel(side), displayName(client.Name), len(room.Game.Names))
	if room.Code == "" { // 사설 방 입장은 조용히
		notifyJoin("숫자 야구", fmt.Sprintf("%s(%s) 입장 (%d/2)",
			displayName(client.Name), nbSideLabel(side), len(room.Game.Names)))
	}

	h.sendToClient(client, NBMessage{
		Type: NBMsgPlayerJoined,
		Payload: map[string]interface{}{
			"yourSide":  side,
			"gameId":    room.Game.ID,
			"sessionId": client.SessionID,
			"roomCode":  room.Code,
		},
	})
	h.broadcastJoined(room, side, client.Name)

	if room.Game.IsReady() {
		h.startGame(room)
	} else {
		h.sendToClient(client, NBMessage{
			Type:    NBMsgWaitingPlayer,
			Payload: map[string]string{"message": "상대방을 기다리는 중..."},
		})
	}
}

// roomForJoin 입장할 방을 찾거나 만든다. 코드가 없으면 공용 대기방, 있으면 그 코드의 사설 방.
// 판이 끝나 재대결을 기다리는 방의 코드로 들어오면 같은 코드로 새 방을 연다.
func (h *NBHub) roomForJoin(code string) *nbRoom {
	if code == "" {
		if room := h.waitingRoom; room != nil {
			h.waitingRoom = nil
			lobbySetWaiting("numberbaseball", false)
			return room
		}
	} else if room := h.privateRooms[code]; room != nil && room.CleanupTimer == nil {
		return room
	}

	room := &nbRoom{Game: NewNBGame(uuid.New().String()), Clients: map[NBSide]*NBClient{}, Code: code}
	h.rooms[room.Game.ID] = room
	if code == "" {
		h.waitingRoom = room
		lobbySetWaiting("numberbaseball", true)
	} else {
		h.privateRooms[code] = room
	}
	log.Printf("[NB] Created new game %s (code=%q)", room.Game.ID, code)
	return room
}

// closeRoom 방을 없앤다. 공용 대기 자리였으면 비우고, 사설 방이면 코드를 돌려놓는다.
func (h *NBHub) closeRoom(room *nbRoom) {
	delete(h.rooms, room.Game.ID)
	if h.privateRooms[room.Code] == room { // 같은 코드로 이미 새 방이 열렸으면 그대로 둔다
		delete(h.privateRooms, room.Code)
	}
	if h.waitingRoom == room {
		h.waitingRoom = nil
		lobbySetWaiting("numberbaseball", false)
	}
}

// broadcastJoined 입장 연출 이벤트
func (h *NBHub) broadcastJoined(room *nbRoom, side NBSide, name string) {
	h.broadcastEvent(room, NBEventPayload{
		Kind:    "joined",
		Seat:    side,
		Name:    name,
		Message: josaf("%s님이 %s(으)로 입장했습니다", displayName(name), nbSideLabel(side)),
	})
}

func (h *NBHub) startGame(room *nbRoom) {
	if err := room.Game.Start(); err != nil {
		return
	}
	game := room.Game

	log.Printf("[숫자야구][경기시작] game=%s | 선공=%s | 후공=%s",
		game.ID, displayName(game.Names[NBFirst]), displayName(game.Names[NBSecond]))
	if !nbRoomHasBot(room) {
		notify("숫자 야구 게임 시작", fmt.Sprintf("%s vs %s",
			displayName(game.Names[NBFirst]), displayName(game.Names[NBSecond])))
	}

	// 연습봇은 입장 즉시 비밀 숫자를 정한다 (생각하는 시간 없이 허브가 대신 뽑는다)
	for _, side := range nbSides {
		if c := room.Clients[side]; c != nil && c.Bot {
			if err := game.SetSecret(side, nbRandomNumber(h.rng)); err == nil {
				h.broadcastSecretSet(room, side, c.Name)
			}
		}
	}

	h.broadcastState(room)
}

// ==================== 게임 액션 ====================

// roomOf 클라이언트가 속한 진행 중인 방
func (h *NBHub) roomOf(client *NBClient) *nbRoom {
	room := h.rooms[client.GameID]
	if room == nil || !room.Game.Ready {
		return nil
	}
	// 그 자리에 지금 앉아 있는 연결만 행동할 수 있다
	if room.Clients[client.Side] != client {
		return nil
	}
	return room
}

func (h *NBHub) handleSetSecret(client *NBClient, msg NBMessage) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload NBSetSecretPayload
	json.Unmarshal(payloadBytes, &payload)

	if err := room.Game.SetSecret(client.Side, payload.Secret); err != nil {
		h.sendError(client, err.Error())
		return
	}

	h.broadcastSecretSet(room, client.Side, client.Name)
	h.broadcastState(room)
}

// broadcastSecretSet 비밀 숫자를 정했다는 사실만 알린다. 숫자는 싣지 않는다.
func (h *NBHub) broadcastSecretSet(room *nbRoom, side NBSide, name string) {
	h.broadcastEvent(room, NBEventPayload{
		Kind:    "secret_set",
		Seat:    side,
		Name:    name,
		Message: fmt.Sprintf("%s님이 비밀 숫자를 정했습니다", displayName(name)),
	})
}

func (h *NBHub) handleGuess(client *NBClient, msg NBMessage) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload NBGuessPayload
	json.Unmarshal(payloadBytes, &payload)

	result, err := room.Game.Guess(client.Side, payload.Guess)
	if err != nil {
		h.sendError(client, err.Error())
		return
	}

	h.broadcastEvent(room, NBEventPayload{
		Kind: "guessed",
		Seat: client.Side,
		Name: client.Name,
		Message: josaf("%s님이 %s을(를) 추리했습니다. %s",
			displayName(client.Name), result.Guess, nbResultLabel(result.Strike, result.Ball)),
	})
	h.broadcastState(room)
	h.finishIfOver(room)
}

// ==================== 상태 뷰 ====================

// buildNBState viewer 가 볼 스냅샷. 내 비밀 숫자만 싣고 상대 것은 어디에도 싣지 않는다.
// 재접속 복원과 일반 갱신이 같은 경로를 쓴다.
func buildNBState(game *NBGame, viewer NBSide, opponentConnected bool) NBGameStatePayload {
	opponent := nbOther(viewer)

	// 내 비밀 숫자: 아직 안 정했으면 nil 로 두어 키 자체를 뺀다
	var yourSecret *string
	if secret, ok := game.Secrets[viewer]; ok {
		s := secret
		yourSecret = &s
	}
	_, opponentReady := game.Secrets[opponent]

	// 시작 전 대기 단계(lobby)는 화면에 없는 단계라 setup 으로 보낸다
	phase := NBPhaseSetup
	if game.Phase == NBPhasePlay || game.Phase == NBPhaseGameOver {
		phase = game.Phase
	}

	return NBGameStatePayload{
		GameID:            game.ID,
		YourSide:          viewer,
		CurrentSide:       game.CurrentSide,
		FirstName:         game.Names[NBFirst],
		SecondName:        game.Names[NBSecond],
		Phase:             phase,
		Digits:            NBDigits,
		MaxRounds:         NBMaxRounds,
		Round:             game.Round,
		YourSecret:        yourSecret,
		YouReady:          yourSecret != nil,
		OpponentReady:     opponentReady,
		YourGuesses:       append([]NBGuess{}, game.Guesses[viewer]...),
		OpponentGuesses:   append([]NBGuess{}, game.Guesses[opponent]...),
		YouSolved:         game.Solved[viewer],
		OpponentSolved:    game.Solved[opponent],
		OpponentConnected: opponentConnected,
	}
}

func (h *NBHub) buildNBState(room *nbRoom, viewer NBSide) NBGameStatePayload {
	opponentConnected := false
	if opponent := room.Clients[nbOther(viewer)]; opponent != nil && opponent.Connected {
		opponentConnected = true
	}
	return buildNBState(room.Game, viewer, opponentConnected)
}

// broadcastState 자리마다 스냅샷을 만들어 보낸다
func (h *NBHub) broadcastState(room *nbRoom) {
	for side, c := range room.Clients {
		if c == nil {
			continue
		}
		h.sendToClient(c, NBMessage{
			Type:    NBMsgGameState,
			Payload: h.buildNBState(room, side),
		})
	}
}

func (h *NBHub) broadcastEvent(room *nbRoom, event NBEventPayload) {
	h.broadcastToRoom(room, NBMessage{Type: NBMsgEvent, Payload: event})
}

// nbGameOverPayload 종료 통보. 이때 비로소 두 비밀 숫자를 공개한다 (안 정한 쪽은 "").
func nbGameOverPayload(game *NBGame) NBGameOverPayload {
	return NBGameOverPayload{
		Winner:       game.Winner,
		WinnerName:   game.Names[game.Winner],
		Reason:       game.EndReason,
		FirstSecret:  game.Secrets[NBFirst],
		SecondSecret: game.Secrets[NBSecond],
		Rounds:       game.Rounds(),
	}
}

// finishIfOver 게임이 끝났으면 결과를 알리고 재대결 창을 연다
func (h *NBHub) finishIfOver(room *nbRoom) {
	game := room.Game
	if game.Phase != NBPhaseGameOver {
		return
	}

	winnerName := game.Names[game.Winner]
	switch game.EndReason {
	case "solved":
		h.broadcastEvent(room, NBEventPayload{
			Kind:    "game_over",
			Seat:    game.Winner,
			Name:    winnerName,
			Message: fmt.Sprintf("%s님이 상대의 비밀 숫자를 맞혔습니다", displayName(winnerName)),
		})
	case "both_solved":
		h.broadcastEvent(room, NBEventPayload{
			Kind:    "game_over",
			Name:    "",
			Message: "두 사람이 같은 라운드에 맞혀 무승부입니다",
		})
	default:
		h.broadcastEvent(room, NBEventPayload{
			Kind:    "game_over",
			Name:    "",
			Message: fmt.Sprintf("%d라운드까지 아무도 맞히지 못해 무승부입니다", NBMaxRounds),
		})
	}

	h.broadcastToRoom(room, NBMessage{Type: NBMsgGameOver, Payload: nbGameOverPayload(game)})

	h.recordResult(room)

	// 재대결 창: 방·세션을 잠시 유지하고 재대결 신청을 기다린다
	room.Rematch = map[NBSide]bool{}
	gameID := game.ID
	room.CleanupTimer = openRematchWindow(&h.sessionManager, room.Clients, func() { h.roomExpired <- gameID })
}

// recordResult 경기 로그·전적 기록
func (h *NBHub) recordResult(room *nbRoom) {
	game := room.Game

	winnerLabel := "무승부"
	recordWinner := ""
	if game.Winner != "" {
		winnerLabel = fmt.Sprintf("%s(%s)", displayName(game.Names[game.Winner]), nbSideLabel(game.Winner))
		recordWinner = displayName(game.Names[game.Winner])
	}

	log.Printf("[숫자야구][경기결과] game=%s | 승자=%s | 사유=%s | 라운드=%d | 소요=%s",
		game.ID, winnerLabel, nbEndReasonLabel(game.EndReason), game.Rounds(), matchDuration(game.StartedAt))

	RecordMatch(MatchRecord{
		Game:     "numberbaseball",
		Players:  displayName(game.Names[NBFirst]) + " vs " + displayName(game.Names[NBSecond]),
		Winner:   recordWinner,
		Reason:   game.EndReason,
		Duration: matchSeconds(game.StartedAt),
		Bot:      nbRoomHasBot(room),
	})
}

// handleRematch 게임 종료 후 재대결 신청. 봇전은 즉시, 사람전은 양쪽 신청 시 재시작.
func (h *NBHub) handleRematch(client *NBClient) {
	room := h.rooms[client.GameID]
	if room == nil || room.Game.Phase != NBPhaseGameOver || room.CleanupTimer == nil {
		return
	}
	if room.Clients[client.Side] != client {
		return
	}
	if room.Rematch == nil {
		room.Rematch = map[NBSide]bool{}
	}
	opponent := room.Clients[nbOther(client.Side)]
	if opponent == nil || (!opponent.Bot && !opponent.Connected) {
		h.sendError(client, opponentLeftMsg)
		return
	}
	room.Rematch[client.Side] = true
	if opponent.Bot || room.Rematch[nbOther(client.Side)] {
		h.restartRematch(room)
		return
	}
	h.sendToClient(opponent, NBMessage{Type: NBMsgRematchOffer})
}

// restartRematch 같은 방에서 새 게임을 시작한다 (연결·세션 유지, 봇은 재소환).
// 새 NBGame 으로 갈아 끼우므로 비밀 숫자와 추리 기록이 모두 비워진다.
func (h *NBHub) restartRematch(room *nbRoom) {
	if room.CleanupTimer != nil {
		room.CleanupTimer.Stop()
		room.CleanupTimer = nil
	}
	room.Rematch = nil

	humans := []*NBClient{}
	hadBot := false
	for _, c := range room.Clients {
		if c == nil {
			continue
		}
		if c.Bot {
			hadBot = true
			h.drop(c.SessionID)
		} else if c.GameID == room.Game.ID {
			humans = append(humans, c)
		}
	}

	game := NewNBGame(room.Game.ID)
	room.Game = game
	room.Clients = map[NBSide]*NBClient{}
	for _, c := range humans {
		side, err := game.AddPlayer(c.Name)
		if err != nil {
			continue
		}
		c.Side = side
		room.Clients[side] = c
		// 프론트가 세션 키를 다시 저장하도록 입장 확인을 재전송한다
		h.sendToClient(c, NBMessage{
			Type: NBMsgPlayerJoined,
			Payload: map[string]interface{}{
				"yourSide":  side,
				"gameId":    game.ID,
				"sessionId": c.SessionID,
				"roomCode":  room.Code,
			},
		})
	}
	if hadBot {
		h.spawnBot(room)
	}

	log.Printf("[숫자야구][재대결] game=%s | 같은 방에서 재시작", game.ID)
	h.startGame(room)
}

// handleRoomExpired 재대결 창이 지나도록 신청이 없으면 방·세션 정리
func (h *NBHub) handleRoomExpired(gameID string) {
	room := h.rooms[gameID]
	if room == nil || room.Game.Phase != NBPhaseGameOver {
		return
	}
	for _, c := range room.Clients {
		if c == nil || c.GameID != gameID {
			continue
		}
		if !c.Bot {
			h.sendToClient(c, NBMessage{Type: NBMsgSessionExpired})
		}
		h.drop(c.SessionID)
		// 같은 연결이 새 게임에 입장할 수 있도록 신원을 비운다
		// (비우지 않으면 join 연타 가드에 걸려 재입장이 막힌다)
		c.SessionID = ""
		c.GameID = ""
	}
	h.closeRoom(room)
}

// ==================== 재접속 / 연결 끊김 ====================

func (h *NBHub) handleDisconnect(client *NBClient) {
	// 게임 참가 전에 끊긴 연결
	if client.SessionID == "" {
		return
	}
	// 이미 새 연결로 교체된 세션의 옛 연결
	if !h.isCurrent(client) {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil {
		h.drop(client.SessionID)
		return
	}

	// 상대를 기다리던 방은 유지할 이유가 없으니 즉시 정리
	if !room.Game.Ready {
		h.closeRoom(room)
		h.drop(client.SessionID)
		return
	}

	// 진행 중인 게임: 유예 시간 동안 세션을 유지하고 재접속을 기다린다
	log.Printf("[숫자야구][연결끊김] game=%s | %s=%s 재접속 대기 시작 (%.0f초)",
		room.Game.ID, nbSideLabel(client.Side), displayName(client.Name), h.grace.Seconds())

	if opponent := room.Clients[nbOther(client.Side)]; opponent != nil {
		h.sendToClient(opponent, NBMessage{
			Type: NBMsgOpponentDisconnected,
			Payload: map[string]interface{}{
				"message":      "상대방 연결이 끊겼습니다. 재접속을 기다리는 중...",
				"graceSeconds": int(h.grace.Seconds()),
			},
		})
	}

	h.startGrace(client.SessionID)
}

// handleGraceExpired 유예 시간 안에 재접속하지 않은 세션 정리.
// 진행 중이던 판(setup·play)은 남은 쪽의 몰수승(forfeit)으로 종료한다.
func (h *NBHub) handleGraceExpired(sessionID string) {
	client, ok := h.expire(sessionID)
	if !ok {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil {
		return
	}

	log.Printf("[숫자야구][재접속실패] game=%s | %s=%s 유예 시간 만료로 게임 종료",
		room.Game.ID, nbSideLabel(client.Side), displayName(client.Name))

	game := room.Game
	forfeited := game.Forfeit(client.Side)
	if forfeited {
		h.broadcastToRoom(room, NBMessage{Type: NBMsgGameOver, Payload: nbGameOverPayload(game)})
		h.recordResult(room)
	}

	if opponent := room.Clients[nbOther(client.Side)]; opponent != nil {
		if !forfeited && !opponent.Bot {
			h.sendToClient(opponent, NBMessage{
				Type:    NBMsgError,
				Payload: map[string]string{"message": "상대방이 재접속하지 않아 게임이 종료되었습니다"},
			})
		}
		// 상대는 로비로 돌아가도록 세션도 만료 처리 (결과 화면은 프론트가 유지)
		h.sendToClient(opponent, NBMessage{Type: NBMsgSessionExpired})
		h.drop(opponent.SessionID)
		// 같은 연결이 새 게임에 입장할 수 있도록 신원을 비운다
		opponent.SessionID = ""
		opponent.GameID = ""
	}

	h.closeRoom(room)
}

// handleRejoin 세션 ID로 기존 게임에 재접속
func (h *NBHub) handleRejoin(client *NBClient, msg NBMessage) {
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload NBRejoinGamePayload
	json.Unmarshal(payloadBytes, &payload)

	// 이미 자리에 앉은 연결은 다른 세션을 이어받을 수 없다.
	// 재접속은 새로 열린 연결이 처음에 한 번 보내는 요청이다.
	if client.SessionID != "" || client.GameID != "" {
		return
	}

	old := h.sessions[payload.SessionID]
	if old == nil || old.Bot {
		h.sendToClient(client, NBMessage{Type: NBMsgSessionExpired})
		return
	}

	room := h.rooms[old.GameID]
	if room == nil {
		h.drop(payload.SessionID)
		h.sendToClient(client, NBMessage{Type: NBMsgSessionExpired})
		return
	}
	if !room.Game.Ready {
		// 상대를 기다리던 방: 옛 연결과 방을 함께 정리하고 새 연결은 처음부터 다시 입장시킨다.
		// 세션만 지우면 주인 없는 대기방이 남아 다음 입장자가 빈자리와 짝지어진다.
		h.closeWaitingRoom(room, old)
		h.sendToClient(client, NBMessage{Type: NBMsgSessionExpired})
		return
	}

	// 유예 타이머 취소
	h.cancelGrace(payload.SessionID)

	// 옛 연결이 아직 살아있다면 강제 종료 (중복 접속 방지)
	if old != client && old.Connected {
		old.Conn.Close()
	}

	// 신원 인계: 새 연결이 기존 플레이어 슬롯을 이어받는다
	client.SessionID = old.SessionID
	client.Name = old.Name
	client.GameID = old.GameID
	client.Side = old.Side
	h.sessions[client.SessionID] = client
	room.Clients[client.Side] = client

	log.Printf("[숫자야구][재접속] game=%s | %s=%s 재접속 완료",
		room.Game.ID, nbSideLabel(client.Side), displayName(client.Name))

	if opponent := room.Clients[nbOther(client.Side)]; opponent != nil {
		h.sendToClient(opponent, NBMessage{Type: NBMsgOpponentReconnected})
	}

	// 현재 게임 상태 전체(내 비밀 숫자와 두 기록 포함)를 내려서 클라이언트 상태를 복원시킨다
	h.sendToClient(client, NBMessage{
		Type:    NBMsgGameState,
		Payload: h.buildNBState(room, client.Side),
	})
	// 끊긴 사이에 판이 끝났다면 결과도 다시 보낸다 (재대결 창이 열려 있는 동안)
	if room.Game.Phase == NBPhaseGameOver {
		h.sendToClient(client, NBMessage{
			Type:    NBMsgRematchStatus,
			Payload: room.CleanupTimer.status(room.Rematch[client.Side], room.Rematch[nbOther(client.Side)]),
		})
		h.sendToClient(client, NBMessage{Type: NBMsgGameOver, Payload: nbGameOverPayload(room.Game)})
	}
}

// closeWaitingRoom 상대를 기다리던 방을 없앤다. 앉아 있던 연결은 신원을 비우고 끊는다.
func (h *NBHub) closeWaitingRoom(room *nbRoom, seated *NBClient) {
	h.closeRoom(room)
	h.drop(seated.SessionID)
	seated.SessionID = ""
	seated.GameID = ""
	if seated.Connected {
		seated.Conn.Close()
	}
}

// ==================== 라벨 / 전송 ====================

// nbSideLabel 자리 한글 표기
func nbSideLabel(side NBSide) string {
	switch side {
	case NBFirst:
		return "선공"
	case NBSecond:
		return "후공"
	}
	return string(side)
}

// nbEndReasonLabel 종료 사유 한글 표기
func nbEndReasonLabel(reason string) string {
	switch reason {
	case "solved":
		return "정답"
	case "both_solved":
		return "무승부 (같은 라운드에 둘 다 정답)"
	case "max_rounds":
		return "무승부 (라운드 소진)"
	case "forfeit":
		return "몰수"
	}
	return reason
}

func (h *NBHub) sendError(client *NBClient, message string) {
	h.sendToClient(client, NBMessage{Type: NBMsgError, Payload: map[string]string{"message": message}})
}

func (h *NBHub) sendToClient(client *NBClient, message NBMessage) {
	if client == nil {
		return
	}
	sendTo(&client.wsClient, message, "[NB] ")
}

func (h *NBHub) broadcastToRoom(room *nbRoom, message NBMessage) {
	for _, c := range room.Clients {
		if c != nil {
			h.sendToClient(c, message)
		}
	}
}

// ==================== WS 핸들러 ====================

func ServeNBWs(hub *NBHub, w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("[NB] Error upgrading connection:", err)
		return
	}

	client := &NBClient{
		wsClient: newWSClient(uuid.New().String(), conn),
		Hub:      hub,
	}

	client.Hub.register <- client

	go writeLoop(conn, client.Send)
	go readLoop(conn, "[NB] ",
		func(msg NBMessage) { hub.gameMessage <- NBGameMessage{Client: client, Message: msg} },
		func() { hub.unregister <- client })
}
