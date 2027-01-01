package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"github.com/google/uuid"
)

// smRoom 게임(순수 상태)과 색별 연결의 매핑
type smRoom struct {
	Game    *SMGame
	Clients map[SMColor]*SMClient

	// ---- 재대결 창 (게임 종료 후) ----
	Rematch      map[SMColor]bool
	CleanupTimer *rematchTimer

	// Code 사설 방 초대 코드 (공용 매칭은 "")
	Code string
}

type SMHub struct {
	// 등록된 클라이언트
	clients map[*SMClient]bool

	// 진행/대기 중인 방 (gameID → room)
	rooms map[string]*smRoom

	// 상대를 기다리는 방
	waitingRoom *smRoom

	// 사설 방 (초대 코드 → 방). 시작한 뒤에도 코드를 쥐고 있고, 방이 없어지거나 판이 끝난 뒤 같은 코드로 새 방이 열리면 놓는다
	privateRooms map[string]*smRoom

	// 클라이언트 등록
	register chan *SMClient

	// 클라이언트 등록 해제
	unregister chan *SMClient

	// 게임 메시지
	gameMessage chan SMGameMessage

	// 재대결 창 만료 알림 (gameID)
	roomExpired chan string

	// 세션·유예 타이머 장부 (sessions/grace/graceExpired 필드 승격)
	sessionManager[*SMClient]
}

type SMGameMessage struct {
	Client  *SMClient
	Message SMMessage
}

func NewSMHub() *SMHub {
	return &SMHub{
		register:       make(chan *SMClient),
		unregister:     make(chan *SMClient),
		clients:        make(map[*SMClient]bool),
		rooms:          make(map[string]*smRoom),
		privateRooms:   make(map[string]*smRoom),
		gameMessage:    make(chan SMGameMessage),
		roomExpired:    make(chan string, 8),
		sessionManager: newSessionManager[*SMClient](),
	}
}

func (h *SMHub) Run() {
	for {
		select {
		case client := <-h.register:
			h.clients[client] = true
			log.Printf("[SM] Client registered: %s", client.ID)

		case client := <-h.unregister:
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				if client.Connected {
					client.Connected = false
					close(client.Send)
				}
				h.handleDisconnect(client)
				log.Printf("[SM] Client unregistered: %s", client.ID)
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

func (h *SMHub) handleGameMessage(gm SMGameMessage) {
	switch gm.Message.Type {
	case SMMsgJoinGame:
		h.handleJoinGame(gm.Client, gm.Message)
	case SMMsgRejoinGame:
		h.handleRejoin(gm.Client, gm.Message)
	case SMMsgMove:
		h.handleMove(gm.Client, gm.Message)
	case SMMsgRematch:
		h.handleRematch(gm.Client)
	}
}

// ==================== 입장 / 매치메이킹 ====================

func (h *SMHub) handleJoinGame(client *SMClient, msg SMMessage) {
	// 버튼 연타 등으로 같은 연결이 두 번 입장하는 것을 막는다
	if client.SessionID != "" {
		return
	}

	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload SMJoinGamePayload
	json.Unmarshal(payloadBytes, &payload)
	// 초기 게임군은 playerName, 이후 게임군은 name. 양쪽 표기를 받는다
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

	// 혼자 연습: 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 먼저 앉아 빨강)
	if payload.VsBot {
		game := NewSMGame(uuid.New().String())
		botRoom := &smRoom{Game: game, Clients: map[SMColor]*SMClient{}}
		h.rooms[game.ID] = botRoom

		color, err := game.AddPlayer(client.Name)
		if err != nil {
			h.sendError(client, err.Error())
			return
		}
		client.GameID = game.ID
		client.Color = color
		botRoom.Clients[color] = client

		log.Printf("[사목][입장] game=%s | %s=%s 봇전 시작",
			game.ID, smColorLabel(color), displayName(client.Name))

		h.sendToClient(client, SMMessage{
			Type: SMMsgPlayerJoined,
			Payload: map[string]interface{}{
				"yourColor": color,
				"gameId":    game.ID,
				"sessionId": client.SessionID,
			},
		})
		h.broadcastJoined(botRoom, color, client.Name)

		h.spawnBot(botRoom)
		h.startGame(botRoom)
		return
	}

	room := h.roomForJoin(code)

	color, err := room.Game.AddPlayer(client.Name)
	if err != nil {
		h.sendError(client, err.Error())
		return
	}
	client.GameID = room.Game.ID
	client.Color = color
	room.Clients[color] = client

	log.Printf("[사목][입장] game=%s | %s=%s 게임 입장 (%d/2)",
		room.Game.ID, smColorLabel(color), displayName(client.Name), len(room.Game.Names))
	if room.Code == "" { // 사설 방 입장은 조용히
		notifyJoin("사목", fmt.Sprintf("%s(%s) 입장 (%d/2)",
			displayName(client.Name), smColorLabel(color), len(room.Game.Names)))
	}

	h.sendToClient(client, SMMessage{
		Type: SMMsgPlayerJoined,
		Payload: map[string]interface{}{
			"yourColor": color,
			"gameId":    room.Game.ID,
			"sessionId": client.SessionID,
			"roomCode":  room.Code,
		},
	})
	h.broadcastJoined(room, color, client.Name)

	if room.Game.IsReady() {
		h.startGame(room)
	} else {
		h.sendToClient(client, SMMessage{
			Type:    SMMsgWaitingPlayer,
			Payload: map[string]string{"message": "상대를 기다리고 있습니다"},
		})
	}
}

// roomForJoin 입장할 방을 찾거나 만든다. 코드가 없으면 공용 대기방, 있으면 그 코드의 사설 방.
// 판이 끝나 재대결을 기다리는 방의 코드로 들어오면 같은 코드로 새 방을 연다.
func (h *SMHub) roomForJoin(code string) *smRoom {
	if code == "" {
		if room := h.waitingRoom; room != nil {
			h.waitingRoom = nil
			lobbySetWaiting("samok", false)
			return room
		}
	} else if room := h.privateRooms[code]; room != nil && room.CleanupTimer == nil {
		return room
	}

	room := &smRoom{Game: NewSMGame(uuid.New().String()), Clients: map[SMColor]*SMClient{}, Code: code}
	h.rooms[room.Game.ID] = room
	if code == "" {
		h.waitingRoom = room
		lobbySetWaiting("samok", true)
	} else {
		h.privateRooms[code] = room
	}
	log.Printf("[SM] Created new game %s (code=%q)", room.Game.ID, code)
	return room
}

// closeRoom 방을 없앤다. 공용 대기 자리였으면 비우고, 사설 방이면 코드를 돌려놓는다.
func (h *SMHub) closeRoom(room *smRoom) {
	delete(h.rooms, room.Game.ID)
	if h.privateRooms[room.Code] == room { // 같은 코드로 이미 새 방이 열렸으면 그대로 둔다
		delete(h.privateRooms, room.Code)
	}
	if h.waitingRoom == room {
		h.waitingRoom = nil
		lobbySetWaiting("samok", false)
	}
}

// broadcastJoined 입장 연출 이벤트
func (h *SMHub) broadcastJoined(room *smRoom, color SMColor, name string) {
	h.broadcastEvent(room, SMEventPayload{
		Kind:    "joined",
		Seat:    color,
		Name:    name,
		Message: josaf("%s님이 %s(으)로 입장했습니다", displayName(name), smColorLabel(color)),
	})
}

func (h *SMHub) startGame(room *smRoom) {
	if err := room.Game.Start(); err != nil {
		return
	}
	game := room.Game

	log.Printf("[사목][경기시작] game=%s | 빨강=%s | 노랑=%s | 선공=빨강",
		game.ID, displayName(game.Names[SMRed]), displayName(game.Names[SMYellow]))
	if !smRoomHasBot(room) {
		notify("사목 게임 시작", fmt.Sprintf("%s vs %s",
			displayName(game.Names[SMRed]), displayName(game.Names[SMYellow])))
	}

	h.broadcastState(room)
}

// ==================== 게임 액션 ====================

// roomOf 클라이언트가 속한 진행 중인 방
func (h *SMHub) roomOf(client *SMClient) *smRoom {
	room := h.rooms[client.GameID]
	if room == nil || !room.Game.Ready {
		return nil
	}
	return room
}

func (h *SMHub) handleMove(client *SMClient, msg SMMessage) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	// col 이 빠진 요청이 0번 줄로 읽히지 않도록 포인터로 받는다
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload struct {
		Col *int `json:"col"`
	}
	if err := json.Unmarshal(payloadBytes, &payload); err != nil || payload.Col == nil {
		h.sendError(client, "돌을 놓을 줄을 골라 주세요")
		return
	}
	col := *payload.Col

	if err := room.Game.Drop(client.Color, col); err != nil {
		h.sendError(client, err.Error())
		return
	}

	h.broadcastEvent(room, SMEventPayload{
		Kind: "placed",
		Seat: client.Color,
		Name: client.Name,
		Message: fmt.Sprintf("%s님이 %d번 줄에 돌을 떨어뜨렸습니다",
			displayName(client.Name), col+1),
	})
	h.broadcastState(room)
	h.finishIfOver(room)
}

// ==================== 상태 뷰 ====================

// buildSMState 게임 스냅샷. 완전 공개 정보라 YourColor 외에는 양측 동일하다.
// 재접속 복원과 일반 갱신이 같은 경로를 쓴다.
func (h *SMHub) buildSMState(room *smRoom, viewer SMColor) SMGameStatePayload {
	game := room.Game

	opponentConnected := false
	if opponent := room.Clients[smOther(viewer)]; opponent != nil && opponent.Connected {
		opponentConnected = true
	}

	// 판은 항상 6×7 로 채워 보낸다 (nil 슬라이스 금지)
	board := make([][]int, SMRows)
	for r := 0; r < SMRows; r++ {
		row := make([]int, SMCols)
		copy(row, game.Board[r][:])
		board[r] = row
	}

	var lastMove *SMCell
	if game.LastMove != nil {
		lm := *game.LastMove
		lastMove = &lm
	}

	return SMGameStatePayload{
		GameID:            game.ID,
		Phase:             game.Phase,
		YourColor:         viewer,
		CurrentColor:      game.CurrentColor,
		RedName:           game.Names[SMRed],
		YellowName:        game.Names[SMYellow],
		Board:             board,
		LegalCols:         game.LegalCols(),
		LastMove:          lastMove,
		MoveCount:         game.MoveCount,
		OpponentConnected: opponentConnected,
	}
}

// broadcastState 색마다 스냅샷을 만들어 보낸다
func (h *SMHub) broadcastState(room *smRoom) {
	for color, c := range room.Clients {
		if c == nil {
			continue
		}
		h.sendToClient(c, SMMessage{
			Type:    SMMsgGameState,
			Payload: h.buildSMState(room, color),
		})
	}
}

func (h *SMHub) broadcastEvent(room *smRoom, event SMEventPayload) {
	h.broadcastToRoom(room, SMMessage{Type: SMMsgEvent, Payload: event})
}

// smGameOverPayload 종료 통보에 싣는 결과. 종료할 때와, 끝난 판에 재접속했을 때 쓴다.
func smGameOverPayload(game *SMGame) SMGameOverPayload {
	line := game.WinLine
	if line == nil {
		line = []SMCell{}
	}
	return SMGameOverPayload{
		Winner:     game.Winner,
		WinnerName: game.Names[game.Winner],
		Reason:     game.EndReason,
		Line:       line,
	}
}

// finishIfOver 게임이 끝났으면 결과를 알리고 재대결 창을 연다
func (h *SMHub) finishIfOver(room *smRoom) {
	game := room.Game
	if game.Phase != SMPhaseGameOver {
		return
	}

	winnerName := game.Names[game.Winner]

	if game.Winner != "" {
		h.broadcastEvent(room, SMEventPayload{
			Kind:    "game_over",
			Seat:    game.Winner,
			Name:    winnerName,
			Message: fmt.Sprintf("%s님이 사목을 완성했습니다", displayName(winnerName)),
		})
	} else {
		h.broadcastEvent(room, SMEventPayload{
			Kind:    "game_over",
			Name:    "",
			Message: "판이 가득 차 무승부입니다",
		})
	}

	h.broadcastToRoom(room, SMMessage{
		Type:    SMMsgGameOver,
		Payload: smGameOverPayload(game),
	})

	h.recordResult(room)

	// 재대결 창: 방·세션을 잠시 유지하고 재대결 신청을 기다린다
	room.Rematch = map[SMColor]bool{}
	gameID := game.ID
	room.CleanupTimer = openRematchWindow(&h.sessionManager, room.Clients, func() { h.roomExpired <- gameID })
}

// recordResult 경기 로그·ntfy·전적 기록
func (h *SMHub) recordResult(room *smRoom) {
	game := room.Game

	winnerLabel := "무승부"
	recordWinner := ""
	if game.Winner != "" {
		winnerLabel = fmt.Sprintf("%s(%s)", displayName(game.Names[game.Winner]), smColorLabel(game.Winner))
		recordWinner = displayName(game.Names[game.Winner])
	}

	log.Printf("[사목][경기결과] game=%s | 승자=%s | 사유=%s | 소요=%s",
		game.ID, winnerLabel, smEndReasonLabel(game.EndReason), matchDuration(game.StartedAt))

	RecordMatch(MatchRecord{
		Game:     "samok",
		Players:  displayName(game.Names[SMRed]) + " vs " + displayName(game.Names[SMYellow]),
		Winner:   recordWinner,
		Reason:   game.EndReason,
		Duration: matchSeconds(game.StartedAt),
		Bot:      smRoomHasBot(room),
	})
}

// handleRematch 게임 종료 후 재대결 신청. 봇전은 즉시, 사람전은 양쪽 신청 시 재시작.
func (h *SMHub) handleRematch(client *SMClient) {
	room := h.rooms[client.GameID]
	if room == nil || room.Game.Phase != SMPhaseGameOver || room.CleanupTimer == nil {
		return
	}
	if room.Rematch == nil {
		room.Rematch = map[SMColor]bool{}
	}
	opponent := room.Clients[smOther(client.Color)]
	if opponent == nil || (!opponent.Bot && !opponent.Connected) {
		h.sendError(client, opponentLeftMsg)
		return
	}
	room.Rematch[client.Color] = true
	if opponent.Bot || room.Rematch[smOther(client.Color)] {
		h.restartRematch(room)
		return
	}
	h.sendToClient(opponent, SMMessage{Type: SMMsgRematchOffer})
}

// restartRematch 같은 방에서 새 게임을 시작한다 (연결·세션 유지, 봇은 재소환)
func (h *SMHub) restartRematch(room *smRoom) {
	if room.CleanupTimer != nil {
		room.CleanupTimer.Stop()
		room.CleanupTimer = nil
	}
	room.Rematch = nil

	humans := []*SMClient{}
	hadBot := false
	for _, c := range room.Clients {
		if c == nil {
			continue
		}
		if c.Bot {
			hadBot = true
			h.drop(c.SessionID)
		} else {
			humans = append(humans, c)
		}
	}

	game := NewSMGame(room.Game.ID)
	room.Game = game
	room.Clients = map[SMColor]*SMClient{}
	for _, c := range humans {
		color, err := game.AddPlayer(c.Name)
		if err != nil {
			continue
		}
		c.Color = color
		room.Clients[color] = c
		// 프론트가 세션 키를 다시 저장하도록 입장 확인을 재전송한다
		h.sendToClient(c, SMMessage{
			Type: SMMsgPlayerJoined,
			Payload: map[string]interface{}{
				"yourColor": color,
				"gameId":    game.ID,
				"sessionId": c.SessionID,
				"roomCode":  room.Code,
			},
		})
	}
	if hadBot {
		h.spawnBot(room)
	}

	log.Printf("[사목][재대결] game=%s | 같은 방에서 재시작", game.ID)
	h.startGame(room)
}

// handleRoomExpired 재대결 창이 지나도록 신청이 없으면 방·세션 정리
func (h *SMHub) handleRoomExpired(gameID string) {
	room := h.rooms[gameID]
	if room == nil || room.Game.Phase != SMPhaseGameOver {
		return
	}
	for _, c := range room.Clients {
		if c == nil {
			continue
		}
		if !c.Bot {
			h.sendToClient(c, SMMessage{Type: SMMsgSessionExpired})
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

func (h *SMHub) handleDisconnect(client *SMClient) {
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
	log.Printf("[사목][연결끊김] game=%s | %s=%s 재접속 대기 시작 (%.0f초)",
		room.Game.ID, smColorLabel(client.Color), displayName(client.Name), h.grace.Seconds())

	if opponent := room.Clients[smOther(client.Color)]; opponent != nil {
		h.sendToClient(opponent, SMMessage{
			Type: SMMsgOpponentDisconnected,
			Payload: map[string]interface{}{
				"message":      "상대 연결이 끊겼습니다. 재접속을 기다리고 있습니다",
				"graceSeconds": int(h.grace.Seconds()),
			},
		})
	}

	h.startGrace(client.SessionID)
}

// handleGraceExpired 유예 시간 안에 재접속하지 않은 세션 정리.
// 진행 중이던 판은 남은 쪽의 몰수승(forfeit)으로 종료한다.
func (h *SMHub) handleGraceExpired(sessionID string) {
	client, ok := h.expire(sessionID)
	if !ok {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil {
		return
	}

	log.Printf("[사목][재접속실패] game=%s | %s=%s 유예 시간 만료로 게임 종료",
		room.Game.ID, smColorLabel(client.Color), displayName(client.Name))

	game := room.Game
	forfeited := false
	if game.Phase == SMPhasePlay {
		forfeited = true
		winner := smOther(client.Color)
		game.Winner = winner
		game.EndReason = "forfeit"
		game.WinLine = []SMCell{}
		game.Phase = SMPhaseGameOver
		game.CurrentColor = ""

		h.broadcastToRoom(room, SMMessage{
			Type: SMMsgGameOver,
			Payload: SMGameOverPayload{
				Winner:     winner,
				WinnerName: game.Names[winner],
				Reason:     "forfeit",
				Line:       []SMCell{},
			},
		})
		h.recordResult(room)
	}

	if opponent := room.Clients[smOther(client.Color)]; opponent != nil {
		if !forfeited && !opponent.Bot {
			h.sendToClient(opponent, SMMessage{
				Type:    SMMsgError,
				Payload: map[string]string{"message": "상대가 재접속하지 않아 게임이 종료되었습니다"},
			})
		}
		// 상대는 로비로 돌아가도록 세션도 만료 처리 (결과 화면은 프론트가 유지)
		h.sendToClient(opponent, SMMessage{Type: SMMsgSessionExpired})
		h.drop(opponent.SessionID)
		// 같은 연결이 새 게임에 입장할 수 있도록 신원을 비운다
		opponent.SessionID = ""
		opponent.GameID = ""
	}

	h.closeRoom(room)
}

// handleRejoin 세션 ID로 기존 게임에 재접속
func (h *SMHub) handleRejoin(client *SMClient, msg SMMessage) {
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload SMRejoinGamePayload
	json.Unmarshal(payloadBytes, &payload)

	// 이미 자리에 앉은 연결은 다른 세션을 이어받을 수 없다.
	// 재접속은 새로 열린 연결이 처음에 한 번 보내는 요청이다.
	if client.SessionID != "" || client.GameID != "" {
		return
	}

	old := h.sessions[payload.SessionID]
	if old == nil || old.Bot {
		h.sendToClient(client, SMMessage{Type: SMMsgSessionExpired})
		return
	}

	room := h.rooms[old.GameID]
	if room == nil {
		h.drop(payload.SessionID)
		h.sendToClient(client, SMMessage{Type: SMMsgSessionExpired})
		return
	}
	if !room.Game.Ready {
		// 상대를 기다리던 방: 옛 연결을 끊긴 것으로 처리해 방을 정리하고, 새 연결은 처음부터 다시 입장시킨다.
		// 세션만 지우면 주인 없는 대기방이 남아 다음 입장자가 빈자리와 짝지어진다.
		h.handleDisconnect(old)
		old.SessionID = ""
		old.GameID = ""
		if old.Connected {
			old.Conn.Close()
		}
		h.sendToClient(client, SMMessage{Type: SMMsgSessionExpired})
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
	client.Color = old.Color
	h.sessions[client.SessionID] = client
	room.Clients[client.Color] = client

	log.Printf("[사목][재접속] game=%s | %s=%s 재접속 완료",
		room.Game.ID, smColorLabel(client.Color), displayName(client.Name))

	if opponent := room.Clients[smOther(client.Color)]; opponent != nil {
		h.sendToClient(opponent, SMMessage{Type: SMMsgOpponentReconnected})
	}

	// 현재 게임 상태 전체를 내려서 클라이언트 상태를 복원시킨다
	h.sendToClient(client, SMMessage{
		Type:    SMMsgGameState,
		Payload: h.buildSMState(room, client.Color),
	})
	// 끊긴 사이에 판이 끝났다면 결과도 다시 보낸다 (재대결 창이 열려 있는 동안)
	if room.Game.Phase == SMPhaseGameOver {
		h.sendToClient(client, SMMessage{
			Type:    SMMsgRematchStatus,
			Payload: room.CleanupTimer.status(room.Rematch[client.Color], room.Rematch[smOther(client.Color)]),
		})
		h.sendToClient(client, SMMessage{Type: SMMsgGameOver, Payload: smGameOverPayload(room.Game)})
	}
}

// ==================== 라벨 / 전송 ====================

// smColorLabel 돌 색 한글 표기
func smColorLabel(color SMColor) string {
	switch color {
	case SMRed:
		return "빨강"
	case SMYellow:
		return "노랑"
	}
	return string(color)
}

// smEndReasonLabel 종료 사유 한글 표기
func smEndReasonLabel(reason string) string {
	switch reason {
	case "four":
		return "사목 완성"
	case "draw":
		return "무승부 (판이 가득 참)"
	case "forfeit":
		return "몰수"
	}
	return reason
}

func (h *SMHub) sendError(client *SMClient, message string) {
	h.sendToClient(client, SMMessage{Type: SMMsgError, Payload: map[string]string{"message": message}})
}

func (h *SMHub) sendToClient(client *SMClient, message SMMessage) {
	if client == nil {
		return
	}
	sendTo(&client.wsClient, message, "[SM] ")
}

func (h *SMHub) broadcastToRoom(room *smRoom, message SMMessage) {
	for _, c := range room.Clients {
		if c != nil {
			h.sendToClient(c, message)
		}
	}
}

// ==================== WS 핸들러 ====================

func ServeSMWs(hub *SMHub, w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("[SM] Error upgrading connection:", err)
		return
	}

	client := &SMClient{
		wsClient: newWSClient(uuid.New().String(), conn),
		Hub:      hub,
	}

	client.Hub.register <- client

	go writeLoop(conn, client.Send)
	go readLoop(conn, "[SM] ",
		func(msg SMMessage) { hub.gameMessage <- SMGameMessage{Client: client, Message: msg} },
		func() { hub.unregister <- client })
}
