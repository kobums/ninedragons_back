package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"github.com/google/uuid"
)

// ckRoom 게임(순수 상태)과 색별 연결의 매핑
type ckRoom struct {
	Game    *CKGame
	Clients map[CKColor]*CKClient

	// ---- 재대결 창 (게임 종료 후) ----
	Rematch      map[CKColor]bool
	CleanupTimer *rematchTimer

	// Code 사설 방 초대 코드 (공용 매칭은 "")
	Code string
}

type CKHub struct {
	// 등록된 클라이언트
	clients map[*CKClient]bool

	// 진행/대기 중인 방 (gameID → room)
	rooms map[string]*ckRoom

	// 상대를 기다리는 방
	waitingRoom *ckRoom

	// 사설 방 (초대 코드 → 방). 시작한 뒤에도 코드를 쥐고 있고, 방이 없어지거나 판이 끝난 뒤 같은 코드로 새 방이 열리면 놓는다
	privateRooms map[string]*ckRoom

	// 클라이언트 등록
	register chan *CKClient

	// 클라이언트 등록 해제
	unregister chan *CKClient

	// 게임 메시지
	gameMessage chan CKGameMessage

	// 재대결 창 만료 알림 (gameID)
	roomExpired chan string

	// 세션·유예 타이머 장부 (sessions/grace/graceExpired 필드 승격)
	sessionManager[*CKClient]
}

type CKGameMessage struct {
	Client  *CKClient
	Message CKMessage
}

func NewCKHub() *CKHub {
	return &CKHub{
		register:       make(chan *CKClient),
		unregister:     make(chan *CKClient),
		clients:        make(map[*CKClient]bool),
		rooms:          make(map[string]*ckRoom),
		privateRooms:   make(map[string]*ckRoom),
		gameMessage:    make(chan CKGameMessage),
		roomExpired:    make(chan string, 8),
		sessionManager: newSessionManager[*CKClient](),
	}
}

func (h *CKHub) Run() {
	for {
		select {
		case client := <-h.register:
			h.clients[client] = true
			log.Printf("[CK] Client registered: %s", client.ID)

		case client := <-h.unregister:
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				if client.Connected {
					client.Connected = false
					close(client.Send)
				}
				h.handleDisconnect(client)
				log.Printf("[CK] Client unregistered: %s", client.ID)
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

func (h *CKHub) handleGameMessage(gm CKGameMessage) {
	switch gm.Message.Type {
	case CKMsgJoinGame:
		h.handleJoinGame(gm.Client, gm.Message)
	case CKMsgRejoinGame:
		h.handleRejoin(gm.Client, gm.Message)
	case CKMsgMove:
		h.handleMove(gm.Client, gm.Message)
	case CKMsgRematch:
		h.handleRematch(gm.Client)
	}
}

// ==================== 입장 / 매치메이킹 ====================

func (h *CKHub) handleJoinGame(client *CKClient, msg CKMessage) {
	// 버튼 연타 등으로 같은 연결이 두 번 입장하는 것을 막는다
	if client.SessionID != "" {
		return
	}

	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload CKJoinGamePayload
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

	// 혼자 연습: 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 먼저 앉아 흑)
	if payload.VsBot {
		game := NewCKGame(uuid.New().String())
		botRoom := &ckRoom{Game: game, Clients: map[CKColor]*CKClient{}}
		h.rooms[game.ID] = botRoom

		color, err := game.AddPlayer(client.Name)
		if err != nil {
			h.sendError(client, err.Error())
			return
		}
		client.GameID = game.ID
		client.Color = color
		botRoom.Clients[color] = client

		log.Printf("[체커][입장] game=%s | %s=%s 봇전 시작",
			game.ID, ckColorLabel(color), displayName(client.Name))

		h.sendToClient(client, CKMessage{
			Type: CKMsgPlayerJoined,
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

	log.Printf("[체커][입장] game=%s | %s=%s 게임 입장 (%d/2)",
		room.Game.ID, ckColorLabel(color), displayName(client.Name), len(room.Game.Names))
	if room.Code == "" { // 사설 방 입장은 조용히
		notifyJoin("체커", fmt.Sprintf("%s(%s) 입장 (%d/2)",
			displayName(client.Name), ckColorLabel(color), len(room.Game.Names)))
	}

	h.sendToClient(client, CKMessage{
		Type: CKMsgPlayerJoined,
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
		h.sendToClient(client, CKMessage{
			Type:    CKMsgWaitingPlayer,
			Payload: map[string]string{"message": "상대방을 기다리는 중..."},
		})
	}
}

// roomForJoin 입장할 방을 찾거나 만든다. 코드가 없으면 공용 대기방, 있으면 그 코드의 사설 방.
// 판이 끝나 재대결을 기다리는 방의 코드로 들어오면 같은 코드로 새 방을 연다.
func (h *CKHub) roomForJoin(code string) *ckRoom {
	if code == "" {
		if room := h.waitingRoom; room != nil {
			h.waitingRoom = nil
			lobbySetWaiting("checkers", false)
			return room
		}
	} else if room := h.privateRooms[code]; room != nil && room.CleanupTimer == nil {
		return room
	}

	room := &ckRoom{Game: NewCKGame(uuid.New().String()), Clients: map[CKColor]*CKClient{}, Code: code}
	h.rooms[room.Game.ID] = room
	if code == "" {
		h.waitingRoom = room
		lobbySetWaiting("checkers", true)
	} else {
		h.privateRooms[code] = room
	}
	log.Printf("[CK] Created new game %s (code=%q)", room.Game.ID, code)
	return room
}

// closeRoom 방을 없앤다. 공용 대기 자리였으면 비우고, 사설 방이면 코드를 돌려놓는다.
func (h *CKHub) closeRoom(room *ckRoom) {
	delete(h.rooms, room.Game.ID)
	if h.privateRooms[room.Code] == room { // 같은 코드로 이미 새 방이 열렸으면 그대로 둔다
		delete(h.privateRooms, room.Code)
	}
	if h.waitingRoom == room {
		h.waitingRoom = nil
		lobbySetWaiting("checkers", false)
	}
}

// broadcastJoined 입장 연출 이벤트
func (h *CKHub) broadcastJoined(room *ckRoom, color CKColor, name string) {
	h.broadcastEvent(room, CKEventPayload{
		Kind:    "joined",
		Seat:    color,
		Name:    name,
		Message: josaf("%s님이 %s(으)로 입장했습니다", displayName(name), ckColorLabel(color)),
	})
}

func (h *CKHub) startGame(room *ckRoom) {
	if err := room.Game.Start(); err != nil {
		return
	}
	game := room.Game

	log.Printf("[체커][경기시작] game=%s | 흑=%s | 백=%s | 선공=흑",
		game.ID, displayName(game.Names[CKBlack]), displayName(game.Names[CKWhite]))
	if !ckRoomHasBot(room) {
		notify("체커 게임 시작", fmt.Sprintf("%s vs %s",
			displayName(game.Names[CKBlack]), displayName(game.Names[CKWhite])))
	}

	h.broadcastState(room)
}

// ==================== 게임 액션 ====================

// roomOf 클라이언트가 속한 진행 중인 방
func (h *CKHub) roomOf(client *CKClient) *ckRoom {
	room := h.rooms[client.GameID]
	if room == nil || !room.Game.Ready {
		return nil
	}
	return room
}

func (h *CKHub) handleMove(client *CKClient, msg CKMessage) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload CKMovePayload
	json.Unmarshal(payloadBytes, &payload)

	result, err := room.Game.Move(client.Color, payload.From, payload.Path)
	if err != nil {
		h.sendError(client, err.Error())
		return
	}

	h.broadcastEvent(room, ckMoveEvent(client.Color, client.Name, result))
	h.broadcastState(room)
	h.finishIfOver(room)
}

// ckMoveEvent 한 수에 이벤트는 하나만 보낸다:
// 승격이 있으면 crowned, 아니면 잡았으면 captured, 아니면 moved.
func ckMoveEvent(color CKColor, name string, result *CKMoveResult) CKEventPayload {
	who := displayName(name)
	event := CKEventPayload{Seat: color, Name: name}
	switch {
	case result.Crowned && result.Captured > 0:
		event.Kind = "crowned"
		event.Message = fmt.Sprintf("%s님이 말 %d개를 잡고 킹이 되었습니다", who, result.Captured)
	case result.Crowned:
		event.Kind = "crowned"
		event.Message = fmt.Sprintf("%s님의 말이 킹이 되었습니다", who)
	case result.Captured > 0:
		event.Kind = "captured"
		event.Message = fmt.Sprintf("%s님이 말 %d개를 잡았습니다", who, result.Captured)
	default:
		event.Kind = "moved"
		event.Message = fmt.Sprintf("%s님이 말을 움직였습니다", who)
	}
	return event
}

// ==================== 상태 뷰 ====================

// buildCKState 게임 스냅샷. 완전 공개 정보라 YourColor 외에는 양측 동일하다.
// 재접속 복원과 일반 갱신이 같은 경로를 쓴다.
func (h *CKHub) buildCKState(room *ckRoom, viewer CKColor) CKGameStatePayload {
	game := room.Game

	opponentConnected := false
	if opponent := room.Clients[ckOther(viewer)]; opponent != nil && opponent.Connected {
		opponentConnected = true
	}

	// 보드는 항상 8×8 로 채워 보낸다 (nil 슬라이스 금지)
	board := make([][]int, CKBoardSize)
	for r := 0; r < CKBoardSize; r++ {
		row := make([]int, CKBoardSize)
		copy(row, game.Board[r][:])
		board[r] = row
	}
	blackCount, whiteCount := ckCount(&game.Board)

	// 합법 수는 서버가 계산해 싣는다 (검증·봇과 같은 열거 함수). 종료 후에는 빈 배열.
	legalMoves := game.LegalMoves()

	var lastMove *CKMove
	if game.LastMove != nil {
		lm := ckCopyMove(*game.LastMove)
		lastMove = &lm
	}

	return CKGameStatePayload{
		GameID:            game.ID,
		Phase:             game.Phase,
		YourColor:         viewer,
		CurrentColor:      game.CurrentColor,
		BlackName:         game.Names[CKBlack],
		WhiteName:         game.Names[CKWhite],
		Board:             board,
		BlackCount:        blackCount,
		WhiteCount:        whiteCount,
		LegalMoves:        legalMoves,
		MustCapture:       ckHasCapture(legalMoves),
		LastMove:          lastMove,
		MoveCount:         game.MoveCount,
		QuietMoves:        game.QuietMoves,
		DrawAt:            CKDrawAt,
		OpponentConnected: opponentConnected,
	}
}

// broadcastState 색마다 스냅샷을 만들어 보낸다
func (h *CKHub) broadcastState(room *ckRoom) {
	for color, c := range room.Clients {
		if c == nil {
			continue
		}
		h.sendToClient(c, CKMessage{
			Type:    CKMsgGameState,
			Payload: h.buildCKState(room, color),
		})
	}
}

func (h *CKHub) broadcastEvent(room *ckRoom, event CKEventPayload) {
	h.broadcastToRoom(room, CKMessage{Type: CKMsgEvent, Payload: event})
}

// ckGameOverPayload 종료 통보에 싣는 결과. 종료할 때와, 끝난 판에 재접속했을 때 쓴다.
func ckGameOverPayload(game *CKGame) CKGameOverPayload {
	blackCount, whiteCount := ckCount(&game.Board)
	return CKGameOverPayload{
		Winner:     game.Winner,
		WinnerName: game.Names[game.Winner],
		Reason:     game.EndReason,
		BlackCount: blackCount,
		WhiteCount: whiteCount,
	}
}

// finishIfOver 게임이 끝났으면 결과를 알리고 재대결 창을 연다
func (h *CKHub) finishIfOver(room *ckRoom) {
	game := room.Game
	if game.Phase != CKPhaseGameOver {
		return
	}

	winnerName := game.Names[game.Winner]

	switch {
	case game.Winner == "":
		h.broadcastEvent(room, CKEventPayload{
			Kind:    "game_over",
			Name:    "",
			Message: fmt.Sprintf("%d수 동안 잡기도 말의 이동도 없어 무승부입니다", CKDrawAt),
		})
	case game.EndReason == "no_moves":
		h.broadcastEvent(room, CKEventPayload{
			Kind:    "game_over",
			Seat:    game.Winner,
			Name:    winnerName,
			Message: fmt.Sprintf("상대가 둘 수 있는 수가 없어 %s님이 이겼습니다", displayName(winnerName)),
		})
	default:
		h.broadcastEvent(room, CKEventPayload{
			Kind:    "game_over",
			Seat:    game.Winner,
			Name:    winnerName,
			Message: fmt.Sprintf("%s님이 상대 말을 모두 잡았습니다", displayName(winnerName)),
		})
	}

	h.broadcastToRoom(room, CKMessage{
		Type:    CKMsgGameOver,
		Payload: ckGameOverPayload(game),
	})

	h.recordResult(room)

	// 재대결 창: 방·세션을 잠시 유지하고 재대결 신청을 기다린다
	room.Rematch = map[CKColor]bool{}
	gameID := game.ID
	room.CleanupTimer = openRematchWindow(&h.sessionManager, room.Clients, func() { h.roomExpired <- gameID })
}

// recordResult 경기 로그·ntfy·전적 기록
func (h *CKHub) recordResult(room *ckRoom) {
	game := room.Game

	winnerLabel := "무승부"
	recordWinner := ""
	if game.Winner != "" {
		winnerLabel = fmt.Sprintf("%s(%s)", displayName(game.Names[game.Winner]), ckColorLabel(game.Winner))
		recordWinner = displayName(game.Names[game.Winner])
	}

	log.Printf("[체커][경기결과] game=%s | 승자=%s | 사유=%s | 소요=%s",
		game.ID, winnerLabel, ckEndReasonLabel(game.EndReason), matchDuration(game.StartedAt))

	RecordMatch(MatchRecord{
		Game:     "checkers",
		Players:  displayName(game.Names[CKBlack]) + " vs " + displayName(game.Names[CKWhite]),
		Winner:   recordWinner,
		Reason:   game.EndReason,
		Duration: matchSeconds(game.StartedAt),
		Bot:      ckRoomHasBot(room),
	})
}

// handleRematch 게임 종료 후 재대결 신청. 봇전은 즉시, 사람전은 양쪽 신청 시 재시작.
func (h *CKHub) handleRematch(client *CKClient) {
	room := h.rooms[client.GameID]
	if room == nil || room.Game.Phase != CKPhaseGameOver || room.CleanupTimer == nil {
		return
	}
	if room.Rematch == nil {
		room.Rematch = map[CKColor]bool{}
	}
	opponent := room.Clients[ckOther(client.Color)]
	if opponent == nil || (!opponent.Bot && !opponent.Connected) {
		h.sendError(client, opponentLeftMsg)
		return
	}
	room.Rematch[client.Color] = true
	if opponent.Bot || room.Rematch[ckOther(client.Color)] {
		h.restartRematch(room)
		return
	}
	h.sendToClient(opponent, CKMessage{Type: CKMsgRematchOffer})
}

// restartRematch 같은 방에서 새 게임을 시작한다 (연결·세션 유지, 봇은 재소환)
func (h *CKHub) restartRematch(room *ckRoom) {
	if room.CleanupTimer != nil {
		room.CleanupTimer.Stop()
		room.CleanupTimer = nil
	}
	room.Rematch = nil

	humans := []*CKClient{}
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

	game := NewCKGame(room.Game.ID)
	room.Game = game
	room.Clients = map[CKColor]*CKClient{}
	for _, c := range humans {
		color, err := game.AddPlayer(c.Name)
		if err != nil {
			continue
		}
		c.Color = color
		room.Clients[color] = c
		// 프론트가 세션 키를 다시 저장하도록 입장 확인을 재전송한다
		h.sendToClient(c, CKMessage{
			Type: CKMsgPlayerJoined,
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

	log.Printf("[체커][재대결] game=%s | 같은 방에서 재시작", game.ID)
	h.startGame(room)
}

// handleRoomExpired 재대결 창이 지나도록 신청이 없으면 방·세션 정리
func (h *CKHub) handleRoomExpired(gameID string) {
	room := h.rooms[gameID]
	if room == nil || room.Game.Phase != CKPhaseGameOver {
		return
	}
	for _, c := range room.Clients {
		if c == nil {
			continue
		}
		if !c.Bot {
			h.sendToClient(c, CKMessage{Type: CKMsgSessionExpired})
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

func (h *CKHub) handleDisconnect(client *CKClient) {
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
	log.Printf("[체커][연결끊김] game=%s | %s=%s 재접속 대기 시작 (%.0f초)",
		room.Game.ID, ckColorLabel(client.Color), displayName(client.Name), h.grace.Seconds())

	if opponent := room.Clients[ckOther(client.Color)]; opponent != nil {
		h.sendToClient(opponent, CKMessage{
			Type: CKMsgOpponentDisconnected,
			Payload: map[string]interface{}{
				"message":      "상대방 연결이 끊겼습니다. 재접속을 기다리는 중...",
				"graceSeconds": int(h.grace.Seconds()),
			},
		})
	}

	h.startGrace(client.SessionID)
}

// handleGraceExpired 유예 시간 안에 재접속하지 않은 세션 정리.
// 진행 중이던 판은 남은 쪽의 몰수승(forfeit)으로 종료한다.
func (h *CKHub) handleGraceExpired(sessionID string) {
	client, ok := h.expire(sessionID)
	if !ok {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil {
		return
	}

	log.Printf("[체커][재접속실패] game=%s | %s=%s 유예 시간 만료로 게임 종료",
		room.Game.ID, ckColorLabel(client.Color), displayName(client.Name))

	game := room.Game
	forfeited := false
	if game.Phase == CKPhasePlay {
		forfeited = true
		winner := ckOther(client.Color)
		game.finish(winner, "forfeit")
		blackCount, whiteCount := ckCount(&game.Board)

		h.broadcastToRoom(room, CKMessage{
			Type: CKMsgGameOver,
			Payload: CKGameOverPayload{
				Winner:     winner,
				WinnerName: game.Names[winner],
				Reason:     "forfeit",
				BlackCount: blackCount,
				WhiteCount: whiteCount,
			},
		})
		h.recordResult(room)
	}

	if opponent := room.Clients[ckOther(client.Color)]; opponent != nil {
		if !forfeited && !opponent.Bot {
			h.sendToClient(opponent, CKMessage{
				Type:    CKMsgError,
				Payload: map[string]string{"message": "상대방이 재접속하지 않아 게임이 종료되었습니다"},
			})
		}
		// 상대는 로비로 돌아가도록 세션도 만료 처리 (결과 화면은 프론트가 유지)
		h.sendToClient(opponent, CKMessage{Type: CKMsgSessionExpired})
		h.drop(opponent.SessionID)
		// 같은 연결이 새 게임에 입장할 수 있도록 신원을 비운다
		opponent.SessionID = ""
		opponent.GameID = ""
	}

	h.closeRoom(room)
}

// handleRejoin 세션 ID로 기존 게임에 재접속
func (h *CKHub) handleRejoin(client *CKClient, msg CKMessage) {
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload CKRejoinGamePayload
	json.Unmarshal(payloadBytes, &payload)

	// 이미 자리에 앉은 연결은 다른 세션을 이어받을 수 없다.
	// 재접속은 새로 열린 연결이 처음에 한 번 보내는 요청이다.
	if client.SessionID != "" || client.GameID != "" {
		return
	}

	old := h.sessions[payload.SessionID]
	if old == nil || old.Bot {
		h.sendToClient(client, CKMessage{Type: CKMsgSessionExpired})
		return
	}

	room := h.rooms[old.GameID]
	if room == nil {
		h.drop(payload.SessionID)
		h.sendToClient(client, CKMessage{Type: CKMsgSessionExpired})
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
		h.sendToClient(client, CKMessage{Type: CKMsgSessionExpired})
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

	log.Printf("[체커][재접속] game=%s | %s=%s 재접속 완료",
		room.Game.ID, ckColorLabel(client.Color), displayName(client.Name))

	if opponent := room.Clients[ckOther(client.Color)]; opponent != nil {
		h.sendToClient(opponent, CKMessage{Type: CKMsgOpponentReconnected})
	}

	// 현재 게임 상태 전체를 내려서 클라이언트 상태를 복원시킨다
	h.sendToClient(client, CKMessage{
		Type:    CKMsgGameState,
		Payload: h.buildCKState(room, client.Color),
	})
	// 끊긴 사이에 판이 끝났다면 결과도 다시 보낸다 (재대결 창이 열려 있는 동안)
	if room.Game.Phase == CKPhaseGameOver {
		h.sendToClient(client, CKMessage{
			Type:    CKMsgRematchStatus,
			Payload: room.CleanupTimer.status(room.Rematch[client.Color], room.Rematch[ckOther(client.Color)]),
		})
		h.sendToClient(client, CKMessage{Type: CKMsgGameOver, Payload: ckGameOverPayload(room.Game)})
	}
}

// ==================== 라벨 / 전송 ====================

// ckColorLabel 말 색 한글 표기
func ckColorLabel(color CKColor) string {
	switch color {
	case CKBlack:
		return "흑"
	case CKWhite:
		return "백"
	}
	return string(color)
}

// ckEndReasonLabel 종료 사유 한글 표기
func ckEndReasonLabel(reason string) string {
	switch reason {
	case "capture_all":
		return "말을 모두 잡음"
	case "no_moves":
		return "둘 수 없음"
	case "draw":
		return "무승부 (80수 규칙)"
	case "forfeit":
		return "몰수"
	}
	return reason
}

func (h *CKHub) sendError(client *CKClient, message string) {
	h.sendToClient(client, CKMessage{Type: CKMsgError, Payload: map[string]string{"message": message}})
}

func (h *CKHub) sendToClient(client *CKClient, message CKMessage) {
	if client == nil {
		return
	}
	sendTo(&client.wsClient, message, "[CK] ")
}

func (h *CKHub) broadcastToRoom(room *ckRoom, message CKMessage) {
	for _, c := range room.Clients {
		if c != nil {
			h.sendToClient(c, message)
		}
	}
}

// ==================== WS 핸들러 ====================

func ServeCKWs(hub *CKHub, w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("[CK] Error upgrading connection:", err)
		return
	}

	client := &CKClient{
		wsClient: newWSClient(uuid.New().String(), conn),
		Hub:      hub,
	}

	client.Hub.register <- client

	go writeLoop(conn, client.Send)
	go readLoop(conn, "[CK] ",
		func(msg CKMessage) { hub.gameMessage <- CKGameMessage{Client: client, Message: msg} },
		func() { hub.unregister <- client })
}
