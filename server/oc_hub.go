package server

import (
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 원카드 차례 제한 시간 (테스트에서 짧게 낮춘다). 지나면 자동으로 oc_draw 와
// 같은 처리를 한다. 마감은 키튼(ek_hub.go)과 같은 방식으로 관리한다.
// StateSeq 가 바뀔 때만 다시 걸고(syncDeadline), 발화는 AfkSeq 로 지나간 것을
// 걸러낸다.
var ocTurnTimeout = 30 * time.Second

// ocRoom 게임(순수 상태)과 좌석별 연결의 매핑
type ocRoom struct {
	Game       *OCGame
	Clients    map[int]*OCClient // seat → client
	PhaseTimer *time.Timer

	// DeadlineSeq 마지막으로 마감을 건 StateSeq. 같은 차례에 스냅샷이 여러 번
	// 나가도(끊김·관전 입장) 마감이 늘어나지 않게 하는 근거다.
	DeadlineSeq int

	// Code 사설 방 초대 코드 (공용 로비는 "")
	Code string

	// Spectators 순수 관전자 연결 (좌석·세션 없음, 재접속 미지원)
	Spectators map[*OCClient]bool

	// LastReact 좌석별 마지막 리액션 발신 시각 (레이트리밋 장부)
	LastReact map[int]time.Time
}

// ocPhaseSignal 마감 타이머의 발화 표식
type ocPhaseSignal struct {
	GameID string
	Seq    int
}

type OCHub struct {
	clients map[*OCClient]bool

	rooms          map[string]*ocRoom
	lobby          *ocRoom
	privateLobbies map[string]*ocRoom
	activeCodes    map[string]string

	register    chan *OCClient
	unregister  chan *OCClient
	gameMessage chan OCGameMessage
	phaseFired  chan ocPhaseSignal

	sessionManager[*OCClient]

	rng *rand.Rand
}

type OCGameMessage struct {
	Client  *OCClient
	Message OCMessage
}

func NewOCHub() *OCHub {
	return &OCHub{
		register:       make(chan *OCClient),
		unregister:     make(chan *OCClient),
		clients:        make(map[*OCClient]bool),
		rooms:          make(map[string]*ocRoom),
		privateLobbies: make(map[string]*ocRoom),
		activeCodes:    make(map[string]string),
		gameMessage:    make(chan OCGameMessage),
		phaseFired:     make(chan ocPhaseSignal, 8),
		sessionManager: newSessionManager[*OCClient](),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (h *OCHub) Run() {
	for {
		select {
		case client := <-h.register:
			h.clients[client] = true
			log.Printf("[OC] Client registered: %s", client.ID)

		case client := <-h.unregister:
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				if client.Connected {
					client.Connected = false
					close(client.Send)
				}
				h.handleDisconnect(client)
				log.Printf("[OC] Client unregistered: %s", client.ID)
			}

		case sessionID := <-h.graceExpired:
			h.handleGraceExpired(sessionID)

		case sig := <-h.phaseFired:
			h.handlePhaseFired(sig)

		case message := <-h.gameMessage:
			h.handleGameMessage(message)
		}
	}
}

func (h *OCHub) handleGameMessage(gm OCGameMessage) {
	// 순수 관전자는 어떤 행동도 할 수 없다
	if h.isSpectator(gm.Client) {
		h.sendError(gm.Client, spectatorDeniedMsg)
		return
	}
	switch gm.Message.Type {
	case OCMsgJoinGame:
		h.handleJoinGame(gm.Client, gm.Message)
	case OCMsgReact:
		h.handleReact(gm.Client, gm.Message)
	case OCMsgFillBots:
		h.handleFillBots(gm.Client)
	case OCMsgStart:
		h.handleStart(gm.Client)
	case OCMsgRejoin:
		h.handleRejoin(gm.Client, gm.Message)
	case OCMsgPlay:
		h.handlePlay(gm.Client, gm.Message)
	case OCMsgDraw:
		h.handleDraw(gm.Client)
	}
}

// ==================== 대기실 ====================

func (h *OCHub) handleJoinGame(client *OCClient, msg OCMessage) {
	// 같은 연결의 재입장(버튼 연타)은 유령 좌석을 만들므로 무시한다
	if client.SessionID != "" {
		return
	}

	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload OCJoinGamePayload
	json.Unmarshal(payloadBytes, &payload)

	// 방 코드 형식이 아니면 자리를 만들기 전에 거절한다
	if !validRoomField(payload.Room) {
		h.sendError(client, roomCodeInvalidMsg)
		return
	}

	// 이미 시작된 사설 방의 코드로 들어오면 관전자로 입장시킨다
	if gameID, ok := h.activeCodes[normalizeRoomCode(payload.Room)]; ok {
		h.addSpectator(h.rooms[gameID], client, payload.Name)
		return
	}

	room := h.lobbyRoomFor(payload.Room)
	seat, err := room.Game.AddPlayer(payload.Name)
	if err != nil {
		if room.Code != "" { // 가득 찬 사설 방은 관전 진입
			h.addSpectator(room, client, payload.Name)
			return
		}
		h.sendError(client, err.Error())
		return
	}

	client.Name = payload.Name
	client.SessionID = uuid.New().String()
	client.GameID = room.Game.ID
	client.Seat = seat
	h.sessions[client.SessionID] = client
	room.Clients[seat] = client

	log.Printf("[원카드][입장] game=%s | seat%d=%s 대기 입장 (%d/%d)",
		room.Game.ID, seat, displayName(client.Name), len(room.Game.Players), OCMaxPlayers)
	if room.Code == "" {
		notifyJoin("원카드", fmt.Sprintf("%s 입장 (%d/%d)",
			displayName(client.Name), len(room.Game.Players), OCMaxPlayers))
	}

	h.sendToClient(client, OCMessage{
		Type: OCMsgPlayerJoined,
		Payload: map[string]interface{}{
			"yourSeat":  seat,
			"gameId":    room.Game.ID,
			"sessionId": client.SessionID,
			"roomCode":  room.Code,
		},
	})

	h.broadcastEvent(room, OCEventPayload{Kind: "joined", Seat: &seat, Name: client.Name,
		Message: fmt.Sprintf("%s님이 입장했습니다", client.Name)})
	h.updateLobbyWaiting(room)
	h.broadcastState(room)
}

// lobbyRoomFor join payload 의 room 값으로 입장할 시작 전 방을 찾거나 만든다
func (h *OCHub) lobbyRoomFor(roomField string) *ocRoom {
	code := normalizeRoomCode(roomField)
	if code == "" {
		if h.lobby == nil {
			game := NewOCGame(uuid.New().String())
			h.lobby = &ocRoom{Game: game, Clients: map[int]*OCClient{}}
			h.rooms[game.ID] = h.lobby
			log.Printf("[OC] Created lobby game %s", game.ID)
		}
		return h.lobby
	}
	if code == roomCodeNew {
		taken := takenCodes(h.privateLobbies)
		for c := range h.activeCodes {
			taken[c] = true
		}
		code = generateRoomCode(h.rng, taken)
	}
	room := h.privateLobbies[code]
	if room == nil {
		game := NewOCGame(uuid.New().String())
		room = &ocRoom{Game: game, Clients: map[int]*OCClient{}, Code: code}
		h.privateLobbies[code] = room
		h.rooms[game.ID] = room
		log.Printf("[OC] Created private room %s (code=%s)", game.ID, code)
	}
	return room
}

// ==================== 관전 / 리액션 ====================

func (h *OCHub) addSpectator(room *ocRoom, client *OCClient, name string) {
	if len(room.Spectators) >= maxSpectators {
		h.sendError(client, spectatorFullMsg)
		return
	}
	if room.Spectators == nil {
		room.Spectators = map[*OCClient]bool{}
	}
	client.Name = name
	client.GameID = room.Game.ID
	room.Spectators[client] = true

	log.Printf("[원카드][관전] game=%s | %s 관전 입장 (%d명)",
		room.Game.ID, displayName(name), len(room.Spectators))

	h.sendToClient(client, OCMessage{
		Type:    OCMsgSpectateJoined,
		Payload: map[string]interface{}{"gameId": room.Game.ID, "roomCode": room.Code},
	})
	h.broadcastState(room)
}

// isSpectator 순수 관전자 연결인지 (좌석 보유자는 false)
func (h *OCHub) isSpectator(client *OCClient) bool {
	if client.GameID == "" {
		return false
	}
	room := h.rooms[client.GameID]
	return room != nil && room.Spectators[client]
}

// handleReact 리액션 이모지. 좌석 보유자만 보낼 수 있다.
func (h *OCHub) handleReact(client *OCClient, msg OCMessage) {
	room := h.rooms[client.GameID]
	if room == nil || client.Seat < 0 {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload OCReactPayload
	json.Unmarshal(payloadBytes, &payload)

	if !reactAllowed(payload.Emoji) {
		return
	}
	if room.LastReact == nil {
		room.LastReact = map[int]time.Time{}
	}
	if !reactPass(room.LastReact, client.Seat, time.Now()) {
		return
	}
	seat := client.Seat
	h.broadcastEvent(room, OCEventPayload{Kind: "react", Seat: &seat, Name: client.Name,
		Message: payload.Emoji})
}

func (h *OCHub) waitingRoomOf(client *OCClient) *ocRoom {
	room := h.rooms[client.GameID]
	if room == nil || room.Game.Ready {
		return nil
	}
	return room
}

// hostSeat 현재 접속 중인 사람의 가장 낮은 좌석
func (h *OCHub) hostSeat(room *ocRoom) int {
	return hostSeatOf(room.Clients)
}

func ocHumanCount(room *ocRoom) int {
	return humanCountOf(room.Clients)
}

// updateLobbyWaiting 로비 현황판 갱신. 사설 방은 노출하지 않는다.
func (h *OCHub) updateLobbyWaiting(room *ocRoom) {
	if room.Code != "" {
		return
	}
	waiting := h.lobby != nil && h.lobby == room && !room.Game.Ready && ocHumanCount(room) >= 1
	lobbySetWaiting("onecard", waiting)
}

// handleFillBots host 가 빈 좌석을 연습봇으로 4인까지 채운 뒤 즉시 시작한다
func (h *OCHub) handleFillBots(client *OCClient) {
	room := h.waitingRoomOf(client)
	if room == nil {
		h.sendError(client, "대기실을 찾을 수 없습니다")
		return
	}
	if client.Seat != h.hostSeat(room) {
		h.sendError(client, "호스트만 봇을 채울 수 있습니다")
		return
	}

	botNo := 0
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			botNo++
		}
	}
	for len(room.Game.Players) < OCFillBotTarget {
		botNo++
		if !h.spawnOCBot(room, fmt.Sprintf("%s%d", botName, botNo)) {
			break
		}
	}

	if room.Game.CanStart() {
		h.startGame(room)
		return
	}
	h.broadcastState(room)
}

func (h *OCHub) handleStart(client *OCClient) {
	room := h.waitingRoomOf(client)
	if room == nil {
		h.sendError(client, "대기실을 찾을 수 없습니다")
		return
	}
	if client.Seat != h.hostSeat(room) {
		h.sendError(client, "호스트만 시작할 수 있습니다")
		return
	}
	if !room.Game.CanStart() {
		h.sendError(client, fmt.Sprintf("%d명 이상 모여야 시작할 수 있습니다", OCMinPlayers))
		return
	}
	h.startGame(room)
}

func (h *OCHub) startGame(room *ocRoom) {
	if err := room.Game.Start(h.rng); err != nil {
		return
	}
	if room.Code != "" {
		delete(h.privateLobbies, room.Code)
		h.activeCodes[room.Code] = room.Game.ID
	} else {
		h.lobby = nil
		lobbySetWaiting("onecard", false)
	}

	names := []string{}
	for _, p := range room.Game.Players {
		names = append(names, displayName(p.Name))
	}
	n := len(room.Game.Players)
	log.Printf("[원카드][경기시작] game=%s | 인원=%d | 선=seat%d | 시작 카드=%s | %v",
		room.Game.ID, n, room.Game.CurrentSeat, room.Game.Top(), names)
	if !ocRoomHasBot(room) {
		notify("원카드 시작", fmt.Sprintf("%d인전 시작", n))
	}

	first := room.Game.CurrentSeat
	h.broadcastEvent(room, OCEventPayload{Kind: "started", Seat: &first,
		Name: room.Game.Players[first].Name,
		Message: fmt.Sprintf("게임을 시작합니다. %s님부터 합니다 (시작 손패 %d장)",
			room.Game.Players[first].Name, ocStartHandSize(n))})
	h.afterProgress(room)
}

// removeFromLobby 대기실에서 좌석을 비우고 남은 좌석을 앞으로 당긴다
func (h *OCHub) removeFromLobby(room *ocRoom, client *OCClient) {
	oldSeat := client.Seat
	room.Game.RemovePlayer(oldSeat)
	delete(room.Clients, oldSeat)

	rebuilt := map[int]*OCClient{}
	for seat, c := range room.Clients {
		if seat > oldSeat {
			c.Seat = seat - 1
			rebuilt[seat-1] = c
		} else {
			rebuilt[seat] = c
		}
	}
	room.Clients = rebuilt

	h.drop(client.SessionID)
	client.GameID = ""
	client.Seat = -1

	log.Printf("[원카드][퇴장] game=%s | %s 대기 퇴장 (%d/%d)",
		room.Game.ID, displayName(client.Name), len(room.Game.Players), OCMaxPlayers)

	if ocHumanCount(room) == 0 {
		for _, c := range room.Clients {
			if c == nil {
				continue
			}
			h.sendToClient(c, OCMessage{Type: OCMsgSessionExpired})
			h.drop(c.SessionID)
		}
		delete(h.rooms, room.Game.ID)
		if h.lobby == room {
			h.lobby = nil
		}
		if room.Code != "" {
			delete(h.privateLobbies, room.Code)
		} else {
			lobbySetWaiting("onecard", false)
		}
		return
	}

	h.broadcastEvent(room, OCEventPayload{Kind: "left", Name: client.Name,
		Message: fmt.Sprintf("%s님이 퇴장했습니다", client.Name)})
	h.updateLobbyWaiting(room)
	h.broadcastState(room)
}

// ==================== 게임 액션 ====================

func (h *OCHub) roomOf(client *OCClient) *ocRoom {
	room := h.rooms[client.GameID]
	if room == nil || !room.Game.Ready {
		return nil
	}
	return room
}

func (h *OCHub) handlePlay(client *OCClient, msg OCMessage) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload OCPlayPayload
	json.Unmarshal(payloadBytes, &payload)

	if err := room.Game.Play(client.Seat, OCCard(payload.Card), payload.Suit); err != nil {
		h.sendError(client, err.Error())
		return
	}
	log.Printf("[원카드][카드] game=%s | seat%d=%s %s 냄 (무늬=%q 받을 카드=%d)",
		room.Game.ID, client.Seat, displayName(client.Name), payload.Card,
		room.Game.ActiveSuit, room.Game.PendingDraw)
	h.afterProgress(room)
}

func (h *OCHub) handleDraw(client *OCClient) {
	room := h.roomOf(client)
	if room == nil {
		h.sendError(client, "게임을 찾을 수 없습니다")
		return
	}
	if err := room.Game.Draw(client.Seat, h.rng); err != nil {
		h.sendError(client, err.Error())
		return
	}
	h.afterProgress(room)
}

// afterProgress 모든 게임 변이 뒤의 공통 마무리. 이벤트 방송, 종료 판정,
// 새 차례의 마감 예약, 스냅샷 방송을 한 번에 처리한다.
func (h *OCHub) afterProgress(room *ocRoom) {
	h.drainEvents(room)
	if room.Game.Phase == OCPhaseGameOver {
		h.finishGame(room)
		return
	}
	h.syncDeadline(room)
	h.broadcastState(room)
}

// drainEvents 순수 규칙이 쌓은 이벤트를 oc_event 로 순서대로 방송한다
func (h *OCHub) drainEvents(room *ocRoom) {
	for _, ev := range room.Game.DrainEvents() {
		payload := OCEventPayload{Kind: ev.Kind, Message: ev.Message}
		if ev.Seat >= 0 && ev.Seat < len(room.Game.Players) {
			seat := ev.Seat
			payload.Seat = &seat
			payload.Name = room.Game.Players[seat].Name
		}
		h.broadcastEvent(room, payload)
	}
}

// ==================== 차례 마감 타이머 (AFK 진행 보장) ====================

// syncDeadline 새 차례(StateSeq 변경)가 열렸을 때만 마감을 다시 건다
func (h *OCHub) syncDeadline(room *ocRoom) {
	game := room.Game
	if room.DeadlineSeq == game.StateSeq {
		return
	}
	room.DeadlineSeq = game.StateSeq

	if game.Phase != OCPhaseTurn {
		h.stopPhaseTimer(room)
		game.Deadline = 0
		return
	}
	h.scheduleDeadline(room, ocTurnTimeout)
}

// scheduleDeadline 마감 타이머 예약. AfkSeq 를 올려 지나간 발화를 구분하고,
// 발화는 허브 채널을 경유하므로 허브 밖에서 상태를 만지지 않는다.
func (h *OCHub) scheduleDeadline(room *ocRoom, dur time.Duration) {
	h.stopPhaseTimer(room)
	room.Game.AfkSeq++
	room.Game.Deadline = time.Now().Add(dur).UnixMilli()
	sig := ocPhaseSignal{GameID: room.Game.ID, Seq: room.Game.AfkSeq}
	room.PhaseTimer = time.AfterFunc(dur, func() {
		h.phaseFired <- sig
	})
}

func (h *OCHub) stopPhaseTimer(room *ocRoom) {
	stopTimer(&room.PhaseTimer)
}

// handlePhaseFired 차례 마감 발화. 자동으로 oc_draw 와 같은 처리를 한다
// (받을 카드가 쌓여 있으면 전부 받는다).
func (h *OCHub) handlePhaseFired(sig ocPhaseSignal) {
	room := h.rooms[sig.GameID]
	if room == nil || room.Game.AfkSeq != sig.Seq {
		return
	}
	game := room.Game
	if game.Phase != OCPhaseTurn {
		return
	}
	seat := game.CurrentSeat
	game.AutoDraw(h.rng)
	log.Printf("[원카드][자동진행] game=%s | seat%d 시간 초과, 자동으로 카드 받기", game.ID, seat)
	h.afterProgress(room)
}

// ==================== 상태 뷰 (은닉의 핵심) ====================

// buildOCState 개인화 게임 스냅샷. 재접속 복원과 일반 갱신이 같은 경로를 쓴다.
//
// 은닉:
//   - yourHand 는 좌석 보유자 본인에게만 실린다 (포인터라 타인·관전자는 키 부재).
//   - 덱 내용은 어디에도 없다. deckLeft 장수와 맨 위 카드(top)만 공개된다.
//   - playable 은 차례인 본인에게만 채워진다. 그 밖에는 [] (항상 배열).
//   - viewerSeat -1(관전자)에서도 절대 패닉하지 않는다.
func (h *OCHub) buildOCState(room *ocRoom, viewerSeat int) OCGameStatePayload {
	game := room.Game

	var yourHand *[]string
	playable := []string{}
	if viewerSeat >= 0 && viewerSeat < len(game.Players) {
		hand := ocSortedCodes(game.Players[viewerSeat].Hand)
		yourHand = &hand
		playable = ocSortedCodes(game.Playable(viewerSeat))
	}

	players := []OCPlayerView{}
	for _, p := range game.Players {
		c := room.Clients[p.Seat]
		players = append(players, OCPlayerView{
			Seat:      p.Seat,
			Name:      p.Name,
			Connected: c != nil && c.Connected,
			Bot:       c != nil && c.Bot,
			HandCount: len(p.Hand),
		})
	}

	var result *OCResultView
	if game.Phase == OCPhaseGameOver {
		result = &OCResultView{WinnerSeat: game.WinnerSeat, Ranking: game.Ranking()}
	}

	endsAt := int64(0)
	if game.Phase == OCPhaseTurn {
		endsAt = game.Deadline
	}

	return OCGameStatePayload{
		GameID:      game.ID,
		RoomCode:    room.Code,
		Phase:       game.Phase,
		HostSeat:    h.hostSeat(room),
		YourSeat:    viewerSeat,
		Spectators:  len(room.Spectators),
		EndsAt:      endsAt,
		CurrentSeat: game.CurrentSeat,
		Direction:   game.Direction,
		DeckLeft:    len(game.Deck),
		Top:         string(game.Top()),
		ActiveSuit:  game.ActiveSuit,
		PendingDraw: game.PendingDraw,
		YourHand:    yourHand,
		Playable:    playable,
		Players:     players,
		LastAction:  game.LastAction,
		Result:      result,
	}
}

// broadcastState 좌석마다 개인화 스냅샷을 만들어 보낸다.
// 관전자에게는 공개 정보만 담긴 스냅샷(viewerSeat -1)이 간다.
func (h *OCHub) broadcastState(room *ocRoom) {
	for seat, c := range room.Clients {
		if c == nil {
			continue
		}
		h.sendToClient(c, OCMessage{
			Type:    OCMsgGameState,
			Payload: h.buildOCState(room, seat),
		})
	}
	if len(room.Spectators) > 0 {
		msg := OCMessage{Type: OCMsgGameState, Payload: h.buildOCState(room, -1)}
		for c := range room.Spectators {
			h.sendToClient(c, msg)
		}
	}
}

func (h *OCHub) broadcastEvent(room *ocRoom, event OCEventPayload) {
	h.broadcastToRoom(room, OCMessage{Type: OCMsgEvent, Payload: event})
}

// finishGame 게임 종료 발표·전적 기록·방 정리 (재대결은 같은 방 코드
// 재입장으로 한다. finishGame 이 코드를 반납한다)
func (h *OCHub) finishGame(room *ocRoom) {
	game := room.Game
	h.stopPhaseTimer(room)
	game.Deadline = 0

	winner := game.WinnerSeat
	winnerName := ""
	if winner >= 0 && winner < len(game.Players) {
		winnerName = game.Players[winner].Name
	}
	names := []string{}
	for _, p := range game.Players {
		names = append(names, displayName(p.Name))
	}

	h.broadcastEvent(room, OCEventPayload{Kind: "game_over", Seat: &winner,
		Name:    winnerName,
		Message: fmt.Sprintf("%s님이 손패를 모두 내고 이겼습니다", winnerName)})
	// 최종 스냅샷을 먼저 보낸 뒤 종료를 알린다 (봇 러너는 oc_game_over 로 끝난다)
	h.broadcastState(room)
	h.broadcastToRoom(room, OCMessage{
		Type: OCMsgGameOver,
		Payload: OCGameOverPayload{
			WinnerSeat: winner,
			WinnerName: winnerName,
			Ranking:    game.Ranking(),
		},
	})

	log.Printf("[원카드][경기결과] game=%s | 승자=seat%d(%s) | 차례=%d | 소요=%s",
		game.ID, winner, displayName(winnerName), game.Turns, matchDuration(game.StartedAt))

	RecordMatch(MatchRecord{
		Game:     "onecard",
		Players:  strings.Join(names, " vs "),
		Winner:   displayName(winnerName),
		Reason:   "hand_empty",
		Duration: matchSeconds(game.StartedAt),
		Bot:      ocRoomHasBot(room),
	})

	h.clearGameSessions(room)
	delete(h.rooms, game.ID)
	if room.Code != "" {
		delete(h.activeCodes, room.Code)
	}
}

// ==================== 재접속 / 연결 끊김 / 봇 대체 ====================

func (h *OCHub) handleDisconnect(client *OCClient) {
	// 순수 관전자 연결 종료. 세션·유예 없이 목록에서만 뗀다.
	if room := h.rooms[client.GameID]; room != nil && room.Spectators[client] {
		delete(room.Spectators, client)
		h.broadcastState(room)
		return
	}
	if client.SessionID == "" {
		return
	}
	if !h.isCurrent(client) {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil {
		h.drop(client.SessionID)
		return
	}

	// 대기 단계: 유예 없이 즉시 좌석을 비운다
	if !room.Game.Ready {
		h.removeFromLobby(room, client)
		return
	}

	log.Printf("[원카드][연결끊김] game=%s | seat%d=%s 재접속 대기 시작 (%.0f초)",
		room.Game.ID, client.Seat, displayName(client.Name), h.grace.Seconds())

	h.broadcastToRoom(room, OCMessage{
		Type: OCMsgPlayerDisconnected,
		Payload: OCPlayerDisconnectedPayload{
			Seat:         client.Seat,
			Name:         client.Name,
			GraceSeconds: int(h.grace.Seconds()),
		},
	})
	h.broadcastState(room)

	h.startGrace(client.SessionID)
}

// handleGraceExpired 유예 안에 재접속하지 않은 좌석은 연습봇으로 대체한다.
// 게임은 끊기지 않고 이어진다.
func (h *OCHub) handleGraceExpired(sessionID string) {
	client, ok := h.expire(sessionID)
	if !ok {
		return
	}

	room := h.rooms[client.GameID]
	if room == nil || room.Game.Phase == OCPhaseGameOver || !room.Game.Ready {
		return
	}

	seat := client.Seat
	log.Printf("[원카드][봇대체] game=%s | seat%d=%s 유예 만료 → 연습봇 대체",
		room.Game.ID, seat, displayName(client.Name))

	bot := h.takeoverOCBot(room, seat, client.Name)
	room.Clients[seat] = bot
	h.sessions[bot.SessionID] = bot

	h.broadcastEvent(room, OCEventPayload{Kind: "bot_takeover", Seat: &seat,
		Name:    client.Name,
		Message: fmt.Sprintf("%s님 자리를 봇이 이어받았습니다", client.Name)})
	// 새 봇이 이 스냅샷을 받아 자기 차례면 즉시 이어간다
	h.broadcastState(room)
}

// handleRejoin 세션 ID로 기존 게임에 재접속
func (h *OCHub) handleRejoin(client *OCClient, msg OCMessage) {
	payloadBytes, _ := json.Marshal(msg.Payload)
	var payload OCRejoinPayload
	json.Unmarshal(payloadBytes, &payload)

	// 이미 자리에 앉은 연결은 다른 세션을 이어받을 수 없다.
	// 재접속은 새로 열린 연결이 처음에 한 번 보내는 요청이다.
	if client.SessionID != "" || client.GameID != "" {
		return
	}

	old := h.sessions[payload.SessionID]
	if old == nil || old.Bot {
		h.sendToClient(client, OCMessage{Type: OCMsgSessionExpired})
		return
	}

	room := h.rooms[old.GameID]
	if room == nil {
		h.drop(payload.SessionID)
		h.sendToClient(client, OCMessage{Type: OCMsgSessionExpired})
		return
	}

	h.cancelGrace(payload.SessionID)

	if old != client && old.Connected {
		old.Conn.Close()
	}

	client.SessionID = old.SessionID
	client.Name = old.Name
	client.GameID = old.GameID
	client.Seat = old.Seat
	h.sessions[client.SessionID] = client
	room.Clients[client.Seat] = client

	log.Printf("[원카드][재접속] game=%s | seat%d=%s 재접속 완료",
		room.Game.ID, client.Seat, displayName(client.Name))

	h.broadcastToRoom(room, OCMessage{
		Type:    OCMsgPlayerReconnected,
		Payload: OCPlayerReconnectedPayload{Seat: client.Seat, Name: client.Name},
	})
	h.broadcastState(room)
}

func (h *OCHub) clearGameSessions(room *ocRoom) {
	clearRoomSessions(&h.sessionManager, room.Clients)
}

// ==================== 전송 ====================

func (h *OCHub) sendError(client *OCClient, message string) {
	h.sendToClient(client, OCMessage{Type: OCMsgError, Payload: OCErrorPayload{Message: message}})
}

func (h *OCHub) sendToClient(client *OCClient, message OCMessage) {
	if client == nil {
		return
	}
	sendTo(&client.wsClient, message, "[OC] ")
}

func (h *OCHub) broadcastToRoom(room *ocRoom, message OCMessage) {
	for _, c := range room.Clients {
		if c != nil {
			h.sendToClient(c, message)
		}
	}
	for c := range room.Spectators {
		h.sendToClient(c, message)
	}
}

// ==================== WS 엔드포인트 ====================

func ServeOCWs(hub *OCHub, w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("[OC] Error upgrading connection:", err)
		return
	}

	client := &OCClient{
		wsClient: newWSClient(uuid.New().String(), conn),
		Hub:      hub,
		Seat:     -1,
	}

	client.Hub.register <- client

	go writeLoop(conn, client.Send)
	go readLoop(conn, "[OC] ",
		func(msg OCMessage) { hub.gameMessage <- OCGameMessage{Client: client, Message: msg} },
		func() { hub.unregister <- client })
}
