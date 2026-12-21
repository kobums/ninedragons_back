package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 테스트에서는 차례 제한 시간을 짧게 낮춘다 (자동 카드 받기)
func init() {
	ocTurnTimeout = 250 * time.Millisecond
}

// ocTestClient 공용 testConn 에 원카드 메시지 타입의 waitFor 를 얹은 래퍼
type ocTestClient struct {
	testConn[OCMessage]
}

func newOCTestServer(t *testing.T, grace time.Duration) (*OCHub, string, func()) {
	t.Helper()
	hub := NewOCHub()
	hub.grace = grace
	go hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeOCWs(hub, w, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return hub, wsURL, ts.Close
}

func ocDial(t *testing.T, url string) *ocTestClient {
	t.Helper()
	return &ocTestClient{dialWS[OCMessage](t, url)}
}

func (c *ocTestClient) waitFor(t *testing.T, msgType OCMessageType) OCMessage {
	t.Helper()
	return c.waitMatch(t, string(msgType), func(m OCMessage) bool { return m.Type == msgType })
}

func ocPayloadMap(t *testing.T, msg OCMessage) map[string]interface{} {
	t.Helper()
	return asPayloadMap(t, msg.Payload)
}

// ocJoin 입장하고 oc_player_joined payload 를 돌려준다
func ocJoin(t *testing.T, c *ocTestClient, name, room string) map[string]interface{} {
	t.Helper()
	c.send(t, OCMessage{Type: OCMsgJoinGame, Payload: OCJoinGamePayload{Name: name, Room: room}})
	return ocPayloadMap(t, c.waitFor(t, OCMsgPlayerJoined))
}

// ocWaitPhase 지정한 phase 의 스냅샷이 올 때까지 소비
func (c *ocTestClient) ocWaitPhase(t *testing.T, phase string) map[string]interface{} {
	t.Helper()
	msg := c.waitMatch(t, "oc_game_state("+phase+")", func(m OCMessage) bool {
		if m.Type != OCMsgGameState {
			return false
		}
		state, ok := m.Payload.(map[string]interface{})
		return ok && state["phase"] == phase
	})
	return ocPayloadMap(t, msg)
}

// ocWaitEvent 지정한 kind 의 oc_event 가 올 때까지 소비
func (c *ocTestClient) ocWaitEvent(t *testing.T, kind string) map[string]interface{} {
	t.Helper()
	msg := c.waitMatch(t, "oc_event("+kind+")", func(m OCMessage) bool {
		if m.Type != OCMsgEvent {
			return false
		}
		p, ok := m.Payload.(map[string]interface{})
		return ok && p["kind"] == kind
	})
	return ocPayloadMap(t, msg)
}

// ocCheckWireState 스냅샷이 계약의 타입을 지키는지 (항상 배열인 필드 등)
func ocCheckWireState(t *testing.T, state map[string]interface{}) {
	t.Helper()
	if _, ok := state["playable"].([]interface{}); !ok {
		t.Fatalf("playable 이 배열이 아니다: %#v", state["playable"])
	}
	if _, ok := state["players"].([]interface{}); !ok {
		t.Fatalf("players 가 배열이 아니다: %#v", state["players"])
	}
	if dir, _ := state["direction"].(float64); dir != 1 && dir != -1 {
		t.Fatalf("direction = %v", state["direction"])
	}
	if seat, _ := state["yourSeat"].(float64); seat >= 0 {
		if _, ok := state["yourHand"].([]interface{}); !ok {
			t.Fatalf("본인 스냅샷의 yourHand 가 배열이 아니다: %#v", state["yourHand"])
		}
	}
}

// ocRunBotGame 4인 봇전 한 판을 완주시키고 (스냅샷으로 센 차례 수, 승자 좌석)을
// 돌려준다. 좌석 0은 서버 연습봇 두뇌(ocBrain)를 WS 로 감싼 드라이버가 잡는다.
func ocRunBotGame(t *testing.T, url string, limit time.Duration) (int, int) {
	t.Helper()
	c := ocDial(t, url)
	defer c.conn.Close()
	ocJoin(t, c, "감독", "")
	c.send(t, OCMessage{Type: OCMsgFillBots}) // 4인까지 채우고 즉시 시작

	brain := newOCBrain()
	turns, lastKey := 0, ""
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		msg := c.waitMatch(t, "state-or-over", func(m OCMessage) bool {
			return m.Type == OCMsgGameState || m.Type == OCMsgGameOver || m.Type == OCMsgError
		})
		switch msg.Type {
		case OCMsgError:
			// 차례 제한 시간과 겹쳐 늦게 도착한 수("자기 차례가 아닙니다")는
			// 넘어간다. 불법 수로 거부된 것만 실패다.
			if text, _ := ocPayloadMap(t, msg)["message"].(string); !strings.Contains(text, "차례가 아닙니다") {
				t.Fatalf("봇 두뇌의 수가 거부됐다: %s", text)
			}

		case OCMsgGameOver:
			over := ocPayloadMap(t, msg)
			winner := int(over["winnerSeat"].(float64))
			if winner < 0 || winner >= OCFillBotTarget {
				t.Fatalf("winnerSeat = %d", winner)
			}
			if name, _ := over["winnerName"].(string); name == "" {
				t.Fatalf("winnerName 부재: %v", over)
			}
			ranking := over["ranking"].([]interface{})
			if len(ranking) != OCFillBotTarget {
				t.Fatalf("ranking 길이 = %d, want %d", len(ranking), OCFillBotTarget)
			}
			total, prev := 0, -1
			for i, rRaw := range ranking {
				r := rRaw.(map[string]interface{})
				count := int(r["handCount"].(float64))
				hand, ok := r["hand"].([]interface{})
				if !ok || len(hand) != count {
					t.Fatalf("ranking[%d] hand = %#v (handCount %d)", i, r["hand"], count)
				}
				if count < prev {
					t.Fatalf("순위가 남은 장수 오름차순이 아니다: %v", ranking)
				}
				prev = count
				total += count
			}
			first := ranking[0].(map[string]interface{})
			if int(first["seat"].(float64)) != winner || int(first["handCount"].(float64)) != 0 {
				t.Fatalf("1위 = %v, 승자 seat%d", first, winner)
			}
			if total >= OCDeckSize {
				t.Fatalf("남은 손패 합 = %d", total)
			}
			return turns, winner

		case OCMsgGameState:
			state := ocPayloadMap(t, msg)
			ocCheckWireState(t, state)
			if state["phase"] == string(OCPhaseTurn) {
				key := fmt.Sprintf("%v|%v|%v|%v|%v", state["currentSeat"], state["top"],
					state["deckLeft"], state["pendingDraw"], state["players"])
				if key != lastKey {
					if lastKey != "" {
						turns++
					}
					lastKey = key
				}
			}
			if reply := brain.decide(msg); reply != nil {
				c.send(t, *reply)
			}
		}
	}
	t.Fatalf("%v 안에 게임이 끝나지 않았다", limit)
	return 0, -1
}

// TestOCFourBotsCompleteGame 봇을 채운 4인 게임이 WS 위에서 완주하는지.
// 가장 중요한 회귀 장치다 (차례 미전환·봇 무응답·종료 판정 감지).
func TestOCFourBotsCompleteGame(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	start := time.Now()
	turns, winner := ocRunBotGame(t, url, 60*time.Second)
	t.Logf("완주: winner=seat%d, %d차례, %.2fs", winner, turns, time.Since(start).Seconds())
	if turns <= 0 {
		t.Fatal("차례가 한 번도 진행되지 않았다")
	}
}

// TestOCBotQualityWS 허브·봇 러너를 거친 4봇 30판의 완주와 평균 차례 수.
// 봇이 제때 응답하지 못해 시간 초과 자동 받기로 흘러가면 한 판이 수십 초로
// 늘어나므로, 판당 제한 시간이 곧 봇 무응답 감지 장치다.
func TestOCBotQualityWS(t *testing.T) {
	if testing.Short() {
		t.Skip("short 모드에서는 건너뛴다")
	}
	_, url, cleanup := newOCTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	const games = 30
	total := 0
	wins := map[int]int{}
	start := time.Now()
	for i := 0; i < games; i++ {
		turns, winner := ocRunBotGame(t, url, 20*time.Second)
		total += turns
		wins[winner]++
	}
	avg := float64(total) / float64(games)
	t.Logf("WS 4봇 %d판 완주, 평균 %.1f차례, 총 %.1fs, 좌석별 승수 %v",
		games, avg, time.Since(start).Seconds(), wins)
	if avg < 15 || avg > 400 {
		t.Fatalf("평균 차례 수 %.1f 가 이상하다", avg)
	}
}

// ocHubRoom 허브 고루틴 없이 결정적으로 검증하기 위한 방 준비.
// 사람 취급 클라이언트 n명을 앉히고 게임을 시작한다.
func ocHubRoom(t *testing.T, n int) (*OCHub, *ocRoom, []*OCClient) {
	t.Helper()
	h := NewOCHub()
	room := h.lobbyRoomFor("")
	clients := make([]*OCClient, n)
	for i := range clients {
		c := &OCClient{wsClient: newBotWSClient(), Hub: h}
		c.Bot = false // 소켓 없는 사람 취급
		c.Name = fmt.Sprintf("P%d", i)
		seat, err := room.Game.AddPlayer(c.Name)
		if err != nil {
			t.Fatalf("AddPlayer: %v", err)
		}
		c.GameID = room.Game.ID
		c.Seat = seat
		room.Clients[seat] = c
		h.sessions[c.SessionID] = c
		clients[i] = c
	}
	h.startGame(room)
	return h, room, clients
}

// ocRig 손패와 맨 위 카드를 결정적으로 갈아 끼운다 (나머지는 전부 덱으로).
// 허브 고루틴 없는 테스트 전용. 차례는 seat0, 시계 방향, 받을 카드 0.
func ocRig(t *testing.T, g *OCGame, hands [][]OCCard, top OCCard) {
	t.Helper()
	used := map[OCCard]bool{top: true}
	for i, hand := range hands {
		g.Players[i].Hand = append([]OCCard{}, hand...)
		for _, c := range hand {
			used[c] = true
		}
	}
	deck := []OCCard{}
	for _, c := range ocFullDeck() {
		if !used[c] {
			deck = append(deck, c)
		}
	}
	g.Deck = deck
	g.Discard = []OCCard{top}
	g.ActiveSuit = ocSuit(top)
	g.PendingDraw = 0
	g.CurrentSeat = 0
	g.Direction = 1
	g.LastAction = nil
	g.Phase = OCPhaseTurn
	g.StateSeq++
	g.DrainEvents()
	if err := ocCheckInvariant(g); err != nil {
		t.Fatalf("테스트 준비 오류: %v", err)
	}
}

// ocDrain 클라이언트 Send 채널에 쌓인 메시지를 raw JSON 으로 꺼낸다
func ocDrain(c *OCClient) []string {
	out := []string{}
	for {
		select {
		case data := <-c.Send:
			out = append(out, string(data))
		default:
			return out
		}
	}
}

func ocSend(h *OCHub, c *OCClient, m OCMessage) {
	h.handleGameMessage(OCGameMessage{Client: c, Message: m})
}

func ocPlayMsg(card, suit string) OCMessage {
	return OCMessage{Type: OCMsgPlay, Payload: OCPlayPayload{Card: card, Suit: suit}}
}

// TestOCHiddenState 은닉과 스냅샷 계약. 허브 고루틴 없이 결정적으로 검증한다.
//   - yourHand 는 본인 스냅샷에만. 타인·관전자의 raw JSON 에는 키 자체가 없다.
//   - 남의 손패와 덱 내용은 어떤 스냅샷에도 실리지 않는다.
//   - playable 은 차례인 본인에게만 채워지고 그 밖에는 [] 다 (항상 배열).
func TestOCHiddenState(t *testing.T) {
	h, room, _ := ocHubRoom(t, 3)
	game := room.Game
	ocRig(t, game, [][]OCCard{
		{"C13", "S4", "H9", "JB"},
		{"D11", "D12"},
		{"C2", "S8", "JC"},
	}, "S5")

	rawOf := func(viewer int) string {
		data, err := json.Marshal(h.buildOCState(room, viewer))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return string(data)
	}

	// ---- yourHand 는 본인 것만, 정렬된 채로 ----
	mine := map[int]string{
		0: `"yourHand":["S4","H9","C13","JB"]`,
		1: `"yourHand":["D11","D12"]`,
		2: `"yourHand":["S8","C2","JC"]`,
	}
	for viewer, want := range mine {
		if raw := rawOf(viewer); !strings.Contains(raw, want) {
			t.Fatalf("viewer %d 본인 손패 부재:\n%s", viewer, raw)
		}
	}
	if raw := rawOf(-1); strings.Contains(raw, "yourHand") {
		t.Fatalf("관전자 스냅샷에 yourHand 유출:\n%s", raw)
	}

	// ---- 남의 카드와 덱 내용은 새어 나가지 않는다 ----
	own := map[int][]OCCard{0: game.Players[0].Hand, 1: game.Players[1].Hand, 2: game.Players[2].Hand}
	for _, viewer := range []int{0, 1, 2, -1} {
		raw := rawOf(viewer)
		for _, c := range ocFullDeck() {
			if c == "S5" || ocHas(own[viewer], c) { // 맨 위 카드와 내 손패만 보인다
				continue
			}
			if strings.Contains(raw, `"`+string(c)+`"`) {
				t.Fatalf("viewer %d 스냅샷에 %s 유출:\n%s", viewer, c, raw)
			}
		}
		if strings.Contains(raw, `"deck":`) || strings.Contains(raw, `"discard":`) {
			t.Fatalf("viewer %d 스냅샷에 덱·버린 더미 내용 유출:\n%s", viewer, raw)
		}
		for _, want := range []string{`"deckLeft":44`, `"top":"S5"`, `"activeSuit":"S"`,
			`"pendingDraw":0`, `"direction":1`, `"currentSeat":0`, `"lastAction":null`, `"result":null`} {
			if !strings.Contains(raw, want) {
				t.Fatalf("viewer %d 스냅샷에 %s 부재:\n%s", viewer, want, raw)
			}
		}
	}

	// ---- playable 은 차례인 본인에게만. 그 밖에는 [] (null 아님) ----
	if raw := rawOf(0); !strings.Contains(raw, `"playable":["S4","JB"]`) {
		t.Fatalf("차례인 사람의 playable 이상:\n%s", raw)
	}
	for _, viewer := range []int{1, 2, -1} {
		if raw := rawOf(viewer); !strings.Contains(raw, `"playable":[]`) {
			t.Fatalf("viewer %d 의 playable 이 [] 가 아니다:\n%s", viewer, raw)
		}
	}
	// 낼 카드가 없는 차례에도 [] 다
	game.Players[0].Hand = []OCCard{"H9", "C13"}
	if raw := rawOf(0); !strings.Contains(raw, `"playable":[]`) {
		t.Fatalf("낼 카드가 없을 때 playable 이 [] 가 아니다:\n%s", raw)
	}
	// 본인이 빈손이면 null 이 아니라 []
	game.Players[1].Hand = []OCCard{}
	if raw := rawOf(1); !strings.Contains(raw, `"yourHand":[]`) {
		t.Fatalf("빈 손패가 [] 가 아니다:\n%s", raw)
	}

	// ---- 계약된 키 집합 그대로인지 (관전자는 yourHand 만 빠진다) ----
	want := []string{"gameId", "roomCode", "phase", "hostSeat", "yourSeat", "spectators",
		"endsAt", "currentSeat", "direction", "deckLeft", "top", "activeSuit", "pendingDraw",
		"playable", "players", "lastAction", "result"}
	for _, viewer := range []int{-1, 0} {
		var got map[string]interface{}
		if err := json.Unmarshal([]byte(rawOf(viewer)), &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		wantN := len(want)
		if viewer >= 0 {
			wantN++
			if _, ok := got["yourHand"]; !ok {
				t.Fatal("본인 스냅샷에 yourHand 부재")
			}
		}
		if len(got) != wantN {
			t.Fatalf("viewer %d 스냅샷 키 = %d개, want %d개: %v", viewer, len(got), wantN, got)
		}
		for _, k := range want {
			if _, ok := got[k]; !ok {
				t.Fatalf("viewer %d 스냅샷에 %q 부재", viewer, k)
			}
		}
		player := got["players"].([]interface{})[0].(map[string]interface{})
		playerKeys := []string{"seat", "name", "connected", "bot", "handCount"}
		if len(player) != len(playerKeys) {
			t.Fatalf("players[] 키 = %v, want %v", player, playerKeys)
		}
		for _, k := range playerKeys {
			if _, ok := player[k]; !ok {
				t.Fatalf("players[] 에 %q 부재", k)
			}
		}
	}
	spec := h.buildOCState(room, -1) // 관전자 시점에서 패닉하지 않는다
	if spec.YourSeat != -1 || spec.YourHand != nil || spec.Playable == nil || len(spec.Players) != 3 {
		t.Fatalf("관전자 스냅샷: yourSeat=%d hand=%v playable=%v", spec.YourSeat, spec.YourHand, spec.Playable)
	}
	// 범위를 벗어난 좌석도 관전자처럼 다룬다
	if out := h.buildOCState(room, 9); out.YourHand != nil || out.Playable == nil {
		t.Fatalf("없는 좌석 스냅샷: %+v", out)
	}
}

// TestOCPlayOverHub 핸들러를 거친 카드 내기. 한 행동의 이벤트가 순서대로
// 나간 뒤 스냅샷이 오고, lastAction 과 playable 이 갱신된다.
func TestOCPlayOverHub(t *testing.T) {
	h, room, clients := ocHubRoom(t, 3)
	game := room.Game
	ocRig(t, game, [][]OCCard{
		{"S11", "S7"},
		{"D3", "D4", "D5"},
		{"S9", "H4", "C6"},
	}, "S5")
	h.afterProgress(room)
	for _, c := range clients {
		ocDrain(c)
	}

	// J: played → skipped → one_card → 스냅샷 (seat1 을 건너뛰고 seat2 차례)
	ocSend(h, clients[0], ocPlayMsg("S11", ""))
	got := ocDrain(clients[1])
	if len(got) != 4 {
		t.Fatalf("메시지 %d건, want 4:\n%s", len(got), strings.Join(got, "\n"))
	}
	wantOrder := []string{`"kind":"played"`, `"kind":"skipped"`, `"kind":"one_card"`, `"type":"oc_game_state"`}
	for i, want := range wantOrder {
		if !strings.Contains(got[i], want) {
			t.Fatalf("메시지 %d = %s, want %s 포함", i, got[i], want)
		}
	}
	if !strings.Contains(got[0], `"seat":0`) || !strings.Contains(got[0], `"name":"P0"`) ||
		!strings.Contains(got[0], `"message":"P0님이 ♠J를 냈습니다"`) {
		t.Fatalf("played 이벤트 = %s", got[0])
	}
	if !strings.Contains(got[1], `"seat":1`) || !strings.Contains(got[1], `"name":"P1"`) {
		t.Fatalf("skipped 이벤트 = %s", got[1])
	}
	if !strings.Contains(got[2], `"message":"P0님 원카드"`) {
		t.Fatalf("one_card 이벤트 = %s", got[2])
	}
	for _, want := range []string{`"currentSeat":2`, `"top":"S11"`, `"activeSuit":"S"`,
		`"lastAction":{"seat":0,"kind":"play","card":"S11"}`, `"playable":[]`} {
		if !strings.Contains(got[3], want) {
			t.Fatalf("seat1 스냅샷에 %s 부재:\n%s", want, got[3])
		}
	}
	state2 := ocDrain(clients[2])
	if last := state2[len(state2)-1]; !strings.Contains(last, `"playable":["S9"]`) {
		t.Fatalf("차례가 된 seat2 의 playable 이상:\n%s", last)
	}
	ocDrain(clients[0])

	// 받기: drew → 스냅샷, lastAction 은 kind·count 만
	ocSend(h, clients[2], OCMessage{Type: OCMsgDraw})
	got = ocDrain(clients[1])
	if len(got) != 2 || !strings.Contains(got[0], `"kind":"drew"`) ||
		!strings.Contains(got[1], `"lastAction":{"seat":2,"kind":"draw","count":1}`) {
		t.Fatalf("받기 뒤 메시지:\n%s", strings.Join(got, "\n"))
	}
	if game.CurrentSeat != 0 {
		t.Fatalf("current = %d", game.CurrentSeat)
	}
	ocDrain(clients[0])
	ocDrain(clients[2])

	// 7 을 무늬 없이 보내면 거부되고 본인에게만 오류가 간다. 상태는 그대로다.
	before := ocSnapshot(game)
	ocSend(h, clients[0], ocPlayMsg("S7", ""))
	errs := ocDrain(clients[0])
	if len(errs) != 1 || !strings.Contains(errs[0], `"type":"oc_error"`) ||
		!strings.Contains(errs[0], "바꿀 무늬를 골라야 합니다") {
		t.Fatalf("무늬 없는 7 응답:\n%s", strings.Join(errs, "\n"))
	}
	if len(ocDrain(clients[1])) != 0 || ocSnapshot(game) != before {
		t.Fatal("거부된 행동이 방송되거나 상태를 바꿨다")
	}

	// 차례가 아닌 사람의 행동도 본인에게만 오류
	ocSend(h, clients[1], OCMessage{Type: OCMsgDraw})
	ocSend(h, clients[1], ocPlayMsg("D3", ""))
	errs = ocDrain(clients[1])
	if len(errs) != 2 || !strings.Contains(errs[0], "자기 차례가 아닙니다") ||
		!strings.Contains(errs[1], "자기 차례가 아닙니다") {
		t.Fatalf("차례 아님 응답:\n%s", strings.Join(errs, "\n"))
	}
	if ocSnapshot(game) != before {
		t.Fatal("차례가 아닌 사람의 행동이 상태를 바꿨다")
	}
}

// TestOCGameOverOverHub 마지막 카드를 내면 종료 이벤트 → 최종 스냅샷(result
// 포함) → oc_game_over 순으로 나가고 방과 세션이 정리된다.
func TestOCGameOverOverHub(t *testing.T) {
	h, room, clients := ocHubRoom(t, 3)
	game := room.Game
	ocRig(t, game, [][]OCCard{
		{"S2"},
		{"D3", "D4", "D5"},
		{"S9", "JC"},
	}, "S5")
	h.afterProgress(room)
	for _, c := range clients {
		ocDrain(c)
	}

	ocSend(h, clients[0], ocPlayMsg("S2", "")) // 마지막 카드가 공격이어도 즉시 승리
	got := ocDrain(clients[1])
	if len(got) != 4 {
		t.Fatalf("메시지 %d건, want 4:\n%s", len(got), strings.Join(got, "\n"))
	}
	wantOrder := []string{`"kind":"played"`, `"kind":"game_over"`, `"type":"oc_game_state"`, `"type":"oc_game_over"`}
	for i, want := range wantOrder {
		if !strings.Contains(got[i], want) {
			t.Fatalf("메시지 %d = %s, want %s 포함", i, got[i], want)
		}
	}
	if !strings.Contains(got[1], "P0님이 손패를 모두 내고 이겼습니다") {
		t.Fatalf("종료 이벤트 = %s", got[1])
	}

	wantRanking := `"ranking":[{"seat":0,"name":"P0","handCount":0,"hand":[]},` +
		`{"seat":2,"name":"P2","handCount":2,"hand":["S9","JC"]},` +
		`{"seat":1,"name":"P1","handCount":3,"hand":["D3","D4","D5"]}]`
	// 최종 스냅샷: result 에 순위와 남은 손패가 공개된다
	for _, want := range []string{`"phase":"game_over"`, `"endsAt":0`, `"pendingDraw":0`,
		`"result":{"winnerSeat":0,` + wantRanking + `}`, `"playable":[]`} {
		if !strings.Contains(got[2], want) {
			t.Fatalf("최종 스냅샷에 %s 부재:\n%s", want, got[2])
		}
	}
	// oc_game_over
	if want := `"payload":{"winnerSeat":0,"winnerName":"P0",` + wantRanking + `}`; !strings.Contains(got[3], want) {
		t.Fatalf("oc_game_over = %s\nwant %s", got[3], want)
	}

	// 방·세션 정리
	if _, ok := h.rooms[game.ID]; ok {
		t.Fatal("종료 뒤 방이 남았다")
	}
	for _, c := range clients {
		if _, ok := h.sessions[c.SessionID]; ok {
			t.Fatalf("종료 뒤 seat%d 세션이 남았다", c.Seat)
		}
	}
	if room.PhaseTimer != nil {
		t.Fatal("종료 뒤 마감 타이머가 남았다")
	}
}

// TestOCDeadline 차례 마감은 차례가 새로 열릴 때만 다시 걸린다. 스냅샷이 다시
// 나가거나 행동이 거부돼도 늘어나지 않고, K 로 같은 사람이 이어 하면 새로 걸린다.
func TestOCDeadline(t *testing.T) {
	h, room, clients := ocHubRoom(t, 3)
	game := room.Game
	ocRig(t, game, [][]OCCard{
		{"S13", "S9", "H7", "D2"},
		{"D3", "D4", "D5"},
		{"C9", "H4", "C6"},
	}, "S5")
	h.afterProgress(room)
	if game.Deadline <= 0 || room.DeadlineSeq != game.StateSeq || room.PhaseTimer == nil {
		t.Fatalf("차례 마감이 걸리지 않았다: deadline=%d", game.Deadline)
	}
	if st := h.buildOCState(room, -1); st.EndsAt != game.Deadline {
		t.Fatalf("endsAt = %d, want %d", st.EndsAt, game.Deadline)
	}
	afk, ends := game.AfkSeq, game.Deadline

	// 스냅샷 재방송·거부된 행동은 마감을 건드리지 않는다
	h.broadcastState(room)
	h.afterProgress(room)
	ocSend(h, clients[1], OCMessage{Type: OCMsgDraw})
	ocSend(h, clients[0], ocPlayMsg("H7", ""))
	if game.AfkSeq != afk || game.Deadline != ends {
		t.Fatalf("마감이 바뀌었다: afk %d→%d", afk, game.AfkSeq)
	}

	// K: 같은 사람이 한 번 더 하지만 차례는 새로 열린다
	ocSend(h, clients[0], ocPlayMsg("S13", ""))
	if game.CurrentSeat != 0 || game.AfkSeq != afk+1 || room.DeadlineSeq != game.StateSeq {
		t.Fatalf("K 뒤 current=%d afk=%d (was %d)", game.CurrentSeat, game.AfkSeq, afk)
	}

	// 지나간 발화는 무시된다
	stale := ocPhaseSignal{GameID: game.ID, Seq: afk}
	h.handlePhaseFired(stale)
	if len(game.Players[0].Hand) != 3 || game.CurrentSeat != 0 {
		t.Fatal("지나간 마감 발화가 자동 받기를 일으켰다")
	}

	// 현재 발화: 자동으로 카드를 받고 다음 사람 차례
	h.handlePhaseFired(ocPhaseSignal{GameID: game.ID, Seq: game.AfkSeq})
	if len(game.Players[0].Hand) != 4 || game.CurrentSeat != 1 {
		t.Fatalf("자동 받기: hand=%d current=%d", len(game.Players[0].Hand), game.CurrentSeat)
	}
	if la := game.LastAction; la == nil || la.Kind != OCActionDraw || la.Count != 1 || la.Seat != 0 {
		t.Fatalf("lastAction = %+v", game.LastAction)
	}
	if game.AfkSeq != afk+2 {
		t.Fatalf("자동 받기 뒤 마감이 다시 걸리지 않았다: afk=%d", game.AfkSeq)
	}
	h.stopPhaseTimer(room)
}

// TestOCLobbyRules 대기실 규칙. 호스트만 시작·봇 채우기를 할 수 있고, 혼자서는
// 시작할 수 없다. 공용 로비는 6명까지다.
func TestOCLobbyRules(t *testing.T) {
	h := NewOCHub()
	newClient := func() *OCClient {
		c := &OCClient{wsClient: newBotWSClient(), Hub: h, Seat: -1}
		c.Bot = false
		c.SessionID = ""
		c.Name = ""
		return c
	}
	join := func(c *OCClient, name string) {
		ocSend(h, c, OCMessage{Type: OCMsgJoinGame, Payload: OCJoinGamePayload{Name: name}})
	}

	host := newClient()
	join(host, "호스트")
	if host.Seat != 0 || host.SessionID == "" || h.lobby == nil {
		t.Fatalf("입장 실패: seat=%d", host.Seat)
	}
	room := h.lobby
	msgs := strings.Join(ocDrain(host), "\n")
	for _, want := range []string{`"type":"oc_player_joined"`, `"yourSeat":0`, `"sessionId":"` + host.SessionID + `"`,
		`"kind":"joined"`, `"phase":"waiting"`, `"top":""`, `"activeSuit":""`, `"direction":1`,
		`"yourHand":[]`, `"playable":[]`, `"currentSeat":-1`, `"hostSeat":0`} {
		if !strings.Contains(msgs, want) {
			t.Fatalf("대기실 메시지에 %s 부재:\n%s", want, msgs)
		}
	}
	lobbyMu.Lock()
	waiting := lobbyWaiting["onecard"]
	lobbyMu.Unlock()
	if !waiting {
		t.Fatal("대기 현황에 onecard 가 올라가지 않았다")
	}

	// 같은 연결의 재입장(연타)은 무시된다
	join(host, "호스트")
	if len(room.Game.Players) != 1 {
		t.Fatalf("연타가 유령 좌석을 만들었다: %d명", len(room.Game.Players))
	}

	// 혼자서는 시작할 수 없다
	ocDrain(host)
	ocSend(h, host, OCMessage{Type: OCMsgStart})
	if got := strings.Join(ocDrain(host), "\n"); !strings.Contains(got, "2명 이상 모여야 시작할 수 있습니다") {
		t.Fatalf("혼자 시작 응답:\n%s", got)
	}

	// 호스트가 아닌 사람은 시작·봇 채우기를 할 수 없다
	guest := newClient()
	join(guest, "손님")
	ocDrain(guest)
	ocSend(h, guest, OCMessage{Type: OCMsgStart})
	ocSend(h, guest, OCMessage{Type: OCMsgFillBots})
	got := strings.Join(ocDrain(guest), "\n")
	if !strings.Contains(got, "호스트만 시작할 수 있습니다") || !strings.Contains(got, "호스트만 봇을 채울 수 있습니다") {
		t.Fatalf("손님의 시작·봇 채우기 응답:\n%s", got)
	}
	if room.Game.Ready {
		t.Fatal("손님이 게임을 시작했다")
	}

	// 시작 전에는 카드를 내거나 받을 수 없다
	ocSend(h, host, ocPlayMsg("S1", ""))
	ocSend(h, host, OCMessage{Type: OCMsgDraw})
	if game := room.Game; game.Phase != OCPhaseWaiting {
		t.Fatalf("phase = %s", game.Phase)
	}

	// 호스트가 시작하면 공용 로비에서 빠지고 대기 현황도 내려간다
	ocDrain(host)
	ocSend(h, host, OCMessage{Type: OCMsgStart})
	game := room.Game
	if !game.Ready || len(game.Players) != 2 || game.Phase != OCPhaseTurn {
		t.Fatalf("시작 뒤 ready=%v players=%d phase=%s", game.Ready, len(game.Players), game.Phase)
	}
	if h.lobby != nil {
		t.Fatal("시작한 방이 공용 로비에 남았다")
	}
	lobbyMu.Lock()
	waiting = lobbyWaiting["onecard"]
	lobbyMu.Unlock()
	if waiting {
		t.Fatal("시작 뒤에도 대기 현황에 남았다")
	}
	msgs = strings.Join(ocDrain(host), "\n")
	for _, want := range []string{`"kind":"started"`, `"phase":"turn"`, `"handCount":7`, `"deckLeft":39`} {
		if !strings.Contains(msgs, want) {
			t.Fatalf("시작 메시지에 %s 부재:\n%s", want, msgs)
		}
	}
	if err := ocCheckInvariant(game); err != nil {
		t.Fatal(err)
	}

	// 리액션은 좌석 보유자가 보내고 전원에게 react 이벤트로 간다
	ocDrain(guest)
	ocSend(h, host, OCMessage{Type: OCMsgReact, Payload: OCReactPayload{Emoji: "👍"}})
	if got := strings.Join(ocDrain(guest), "\n"); !strings.Contains(got, `"kind":"react"`) || !strings.Contains(got, "👍") {
		t.Fatalf("리액션 미전달:\n%s", got)
	}
	h.stopPhaseTimer(room)

	// 공용 로비는 6명까지. 일곱째는 오류를 받는다.
	h2 := NewOCHub()
	var last *OCClient
	for i := 0; i < OCMaxPlayers+1; i++ {
		c := &OCClient{wsClient: newBotWSClient(), Hub: h2, Seat: -1}
		c.Bot = false
		c.SessionID = ""
		ocSend(h2, c, OCMessage{Type: OCMsgJoinGame, Payload: OCJoinGamePayload{Name: fmt.Sprintf("손님%d", i)}})
		last = c
	}
	if len(h2.lobby.Game.Players) != OCMaxPlayers || last.SessionID != "" {
		t.Fatalf("정원 초과 입장: %d명", len(h2.lobby.Game.Players))
	}
	if got := strings.Join(ocDrain(last), "\n"); !strings.Contains(got, "자리가 없습니다 (최대 6명)") {
		t.Fatalf("정원 초과 응답:\n%s", got)
	}
	lobbySetWaiting("onecard", false)
}

// TestOCFillBots 호스트의 봇 채우기는 4인까지 채우고 바로 시작한다
func TestOCFillBots(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	host := ocDial(t, url)
	defer host.conn.Close()
	ocJoin(t, host, "감독", "")
	host.send(t, OCMessage{Type: OCMsgFillBots})

	started := host.ocWaitEvent(t, "started")
	if msg, _ := started["message"].(string); !strings.Contains(msg, "시작 손패 7장") {
		t.Fatalf("시작 이벤트 = %v", started)
	}
	state := host.ocWaitPhase(t, string(OCPhaseTurn))
	ocCheckWireState(t, state)
	players := state["players"].([]interface{})
	if len(players) != OCFillBotTarget {
		t.Fatalf("인원 = %d, want %d", len(players), OCFillBotTarget)
	}
	for i, pRaw := range players {
		p := pRaw.(map[string]interface{})
		wantBot, wantName := i > 0, "감독"
		if i > 0 {
			wantName = fmt.Sprintf("%s%d", botName, i)
		}
		if p["bot"] != wantBot || p["name"] != wantName || p["connected"] != true {
			t.Fatalf("좌석 %d = %v", i, p)
		}
	}
	if int(state["hostSeat"].(float64)) != 0 || int(state["yourSeat"].(float64)) != 0 {
		t.Fatalf("hostSeat=%v yourSeat=%v", state["hostSeat"], state["yourSeat"])
	}
	if len(state["yourHand"].([]interface{})) != 7 {
		t.Fatalf("시작 손패 = %v", state["yourHand"])
	}
}

// TestOCRoomCodeAndSpectate 방 코드 발급·코드 입장·시작 후 코드 관전 진입.
// 관전자 스냅샷은 yourSeat -1 에 yourHand 부재. 행동은 전부 차단된다.
func TestOCRoomCodeAndSpectate(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	host := ocDial(t, url)
	defer host.conn.Close()
	joined := ocJoin(t, host, "호스트", "NEW")
	code, _ := joined["roomCode"].(string)
	if len(code) != roomCodeLen {
		t.Fatalf("roomCode = %q, want %d자", code, roomCodeLen)
	}

	guest := ocDial(t, url)
	defer guest.conn.Close()
	guestJoined := ocJoin(t, guest, "친구", strings.ToLower(code))
	if guestJoined["roomCode"] != code || int(guestJoined["yourSeat"].(float64)) != 1 {
		t.Fatalf("코드 입장 실패: %v", guestJoined)
	}

	host.send(t, OCMessage{Type: OCMsgStart})
	state := host.ocWaitPhase(t, string(OCPhaseTurn))
	ocCheckWireState(t, state)
	if state["roomCode"] != code || len(state["players"].([]interface{})) != 2 {
		t.Fatalf("시작 실패: %v", state["players"])
	}
	hand, ok := state["yourHand"].([]interface{})
	if !ok || len(hand) != 7 {
		t.Fatalf("본인 손패 = %v", state["yourHand"])
	}
	if int(state["deckLeft"].(float64)) != OCDeckSize-7*2-1 {
		t.Fatalf("deckLeft = %v", state["deckLeft"])
	}
	top, _ := state["top"].(string)
	if top == "" || ocIsJoker(OCCard(top)) || state["activeSuit"] != ocSuit(OCCard(top)) {
		t.Fatalf("시작 스냅샷 top=%v activeSuit=%v", state["top"], state["activeSuit"])
	}
	if int(state["pendingDraw"].(float64)) != 0 || int(state["direction"].(float64)) != 1 ||
		state["lastAction"] != nil || state["result"] != nil {
		t.Fatalf("시작 스냅샷 이상: %v", state)
	}
	if ends := int64(state["endsAt"].(float64)); ends <= time.Now().UnixMilli()-1000 {
		t.Fatalf("endsAt = %d, want 앞으로의 unixMillis", ends)
	}

	// 시작된 방의 코드로 들어오면 관전자
	spec := ocDial(t, url)
	defer spec.conn.Close()
	spec.send(t, OCMessage{Type: OCMsgJoinGame,
		Payload: OCJoinGamePayload{Name: "구경꾼", Room: code}})
	specJoined := ocPayloadMap(t, spec.waitFor(t, OCMsgSpectateJoined))
	if specJoined["roomCode"] != code {
		t.Fatalf("관전 입장 roomCode = %v", specJoined["roomCode"])
	}

	specState := ocPayloadMap(t, spec.waitFor(t, OCMsgGameState))
	ocCheckWireState(t, specState)
	if int(specState["yourSeat"].(float64)) != -1 {
		t.Fatalf("관전자 yourSeat = %v, want -1", specState["yourSeat"])
	}
	if leaked, ok := specState["yourHand"]; ok {
		t.Fatalf("관전자에게 손패 유출: %v", leaked)
	}
	if got := specState["playable"].([]interface{}); len(got) != 0 {
		t.Fatalf("관전자 playable = %v", got)
	}
	if int(specState["spectators"].(float64)) != 1 {
		t.Fatalf("관전자 수 = %v", specState["spectators"])
	}

	// 관전자는 어떤 행동도 못 한다
	spec.send(t, OCMessage{Type: OCMsgDraw})
	errPayload := ocPayloadMap(t, spec.waitFor(t, OCMsgError))
	if errPayload["message"] != spectatorDeniedMsg {
		t.Fatalf("관전자 차단 문구 = %v", errPayload["message"])
	}
}

// TestOCTurnTimeoutAutoDraw 접속만 유지한 채 아무것도 하지 않으면 차례 제한
// 시간 뒤에 자동으로 1장을 받고 차례가 넘어간다.
func TestOCTurnTimeoutAutoDraw(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	host := ocDial(t, url)
	defer host.conn.Close()
	ocJoin(t, host, "잠수1", "")

	guest := ocDial(t, url)
	defer guest.conn.Close()
	ocJoin(t, guest, "잠수2", "")

	host.send(t, OCMessage{Type: OCMsgStart})
	state := host.ocWaitPhase(t, string(OCPhaseTurn))
	first := int(state["currentSeat"].(float64))
	firstEnds := int64(state["endsAt"].(float64))
	if firstEnds <= 0 {
		t.Fatalf("turn 스냅샷의 endsAt = %d, want unixMillis", firstEnds)
	}

	// guest 는 더 읽지 않는다. 백그라운드로 비워 버퍼 포화만 막는다.
	go func() {
		for {
			if _, _, err := guest.conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ev := host.ocWaitEvent(t, "drew")
	if int(ev["seat"].(float64)) != first || !strings.Contains(ev["message"].(string), "1장을 받았습니다") {
		t.Fatalf("자동 받기 이벤트 = %v", ev)
	}
	after := ocPayloadMap(t, host.waitFor(t, OCMsgGameState))
	if int(after["currentSeat"].(float64)) != 1-first {
		t.Fatalf("자동 받기 뒤 currentSeat = %v, want %d", after["currentSeat"], 1-first)
	}
	players := after["players"].([]interface{})
	if got := int(players[first].(map[string]interface{})["handCount"].(float64)); got != 8 {
		t.Fatalf("자동 받기 뒤 손패 = %d, want 8", got)
	}
	la := after["lastAction"].(map[string]interface{})
	if la["kind"] != OCActionDraw || int(la["seat"].(float64)) != first || int(la["count"].(float64)) != 1 {
		t.Fatalf("lastAction = %v", la)
	}
	if ends := int64(after["endsAt"].(float64)); ends <= firstEnds {
		t.Fatalf("다음 차례의 endsAt 이 새로 걸리지 않았다: %d → %d", firstEnds, ends)
	}

	// 다음 사람도 방치하면 같은 처리가 이어진다
	ev = host.ocWaitEvent(t, "drew")
	if int(ev["seat"].(float64)) != 1-first {
		t.Fatalf("두 번째 자동 받기 이벤트 = %v", ev)
	}
}

// TestOCReconnect 재접속 3종. 끊김 알림, 세션 복원(손패 그대로), 만료 세션 거절.
func TestOCReconnect(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, 10*time.Second)
	defer cleanup()

	host := ocDial(t, url)
	defer host.conn.Close()
	ocJoin(t, host, "호스트", "")

	guest := ocDial(t, url)
	guestJoined := ocJoin(t, guest, "친구", "")
	sessionID, _ := guestJoined["sessionId"].(string)
	if sessionID == "" {
		t.Fatal("sessionId 부재")
	}

	host.send(t, OCMessage{Type: OCMsgStart})
	host.ocWaitPhase(t, string(OCPhaseTurn))
	before := guest.ocWaitPhase(t, string(OCPhaseTurn))
	beforeHand := before["yourHand"].([]interface{})

	// ① 끊김 알림
	guest.conn.Close()
	dis := ocPayloadMap(t, host.waitFor(t, OCMsgPlayerDisconnected))
	if int(dis["seat"].(float64)) != 1 || int(dis["graceSeconds"].(float64)) != 10 || dis["name"] != "친구" {
		t.Fatalf("끊김 알림 = %v", dis)
	}
	gone := ocPayloadMap(t, host.waitFor(t, OCMsgGameState))
	if p := gone["players"].([]interface{})[1].(map[string]interface{}); p["connected"] != false {
		t.Fatalf("끊긴 좌석의 connected = %v", p["connected"])
	}

	// ② 세션 복원. 손패가 그대로 돌아온다 (그사이 자동 받기로 늘 수는 있다).
	back := ocDial(t, url)
	defer back.conn.Close()
	back.send(t, OCMessage{Type: OCMsgRejoin, Payload: OCRejoinPayload{SessionID: sessionID}})
	re := ocPayloadMap(t, host.waitFor(t, OCMsgPlayerReconnected))
	if int(re["seat"].(float64)) != 1 || re["name"] != "친구" {
		t.Fatalf("재접속 알림 = %v", re)
	}
	restored := ocPayloadMap(t, back.waitFor(t, OCMsgGameState))
	ocCheckWireState(t, restored)
	if int(restored["yourSeat"].(float64)) != 1 {
		t.Fatalf("복원 yourSeat = %v", restored["yourSeat"])
	}
	hand, ok := restored["yourHand"].([]interface{})
	if !ok || len(hand) < len(beforeHand) {
		t.Fatalf("복원 손패 = %v (끊기기 전 %v)", restored["yourHand"], beforeHand)
	}
	held := map[interface{}]bool{}
	for _, c := range hand {
		held[c] = true
	}
	for _, c := range beforeHand {
		if !held[c] {
			t.Fatalf("복원 손패에 %v 가 없다: %v", c, hand)
		}
	}

	// ③ 만료(없는) 세션 거절
	ghost := ocDial(t, url)
	defer ghost.conn.Close()
	ghost.send(t, OCMessage{Type: OCMsgRejoin, Payload: OCRejoinPayload{SessionID: "없는-세션"}})
	ghost.waitFor(t, OCMsgSessionExpired)
}

// TestOCBotTakeover 유예 만료 좌석은 연습봇이 이어받고 게임은 계속된다
func TestOCBotTakeover(t *testing.T) {
	_, url, cleanup := newOCTestServer(t, 80*time.Millisecond)
	defer cleanup()

	host := ocDial(t, url)
	defer host.conn.Close()
	ocJoin(t, host, "감독", "")

	guest := ocDial(t, url)
	ocJoin(t, guest, "이탈자", "")

	host.send(t, OCMessage{Type: OCMsgStart})
	host.ocWaitPhase(t, string(OCPhaseTurn))

	guest.conn.Close()

	ev := host.ocWaitEvent(t, "bot_takeover")
	if ev["name"] != "이탈자" || int(ev["seat"].(float64)) != 1 {
		t.Fatalf("봇 대체 이벤트 = %v", ev)
	}
	taken := ocPayloadMap(t, host.waitFor(t, OCMsgGameState))
	seat1 := taken["players"].([]interface{})[1].(map[string]interface{})
	if seat1["bot"] != true || seat1["name"] != "이탈자" || seat1["connected"] != true {
		t.Fatalf("대체된 좌석 = %v", seat1)
	}

	// 봇이 이어받았으므로 게임은 계속 진행돼 끝난다
	brain := newOCBrain()
	if reply := brain.decide(OCMessage{Type: OCMsgGameState, Payload: taken}); reply != nil {
		host.send(t, *reply)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		msg := host.waitMatch(t, "state-or-over", func(m OCMessage) bool {
			return m.Type == OCMsgGameState || m.Type == OCMsgGameOver
		})
		if msg.Type == OCMsgGameOver {
			over := ocPayloadMap(t, msg)
			if int(over["winnerSeat"].(float64)) < 0 {
				t.Fatalf("winnerSeat = %v", over["winnerSeat"])
			}
			return
		}
		if reply := brain.decide(msg); reply != nil {
			host.send(t, *reply)
		}
	}
	t.Fatal("봇 대체 후 게임이 끝나지 않았다")
}

// TestOCBrainOverWire 봇 두뇌는 자기 차례의 스냅샷에만, 같은 차례에는 한 번만
// 응답하고, 고른 수는 서버가 계산한 playable 안에 있다.
func TestOCBrainOverWire(t *testing.T) {
	h, room, _ := ocHubRoom(t, 3)
	game := room.Game
	ocRig(t, game, [][]OCCard{
		{"S9", "H7", "D2"},
		{"D3", "D4", "D5"},
		{"C9", "H4", "C6"},
	}, "S5")
	h.afterProgress(room)
	defer h.stopPhaseTimer(room)

	wire := func(viewer int) OCMessage {
		data, _ := json.Marshal(OCMessage{Type: OCMsgGameState, Payload: h.buildOCState(room, viewer)})
		var msg OCMessage
		json.Unmarshal(data, &msg)
		return msg
	}

	brain := newOCBrain()
	if reply := brain.decide(wire(1)); reply != nil {
		t.Fatalf("차례가 아닌데 응답했다: %+v", reply)
	}
	if reply := brain.decide(wire(-1)); reply != nil {
		t.Fatalf("관전 시점에 응답했다: %+v", reply)
	}
	reply := brain.decide(wire(0))
	if reply == nil || reply.Type != OCMsgPlay {
		t.Fatalf("자기 차례 응답 = %+v", reply)
	}
	payload := reply.Payload.(OCPlayPayload)
	if !reflect.DeepEqual(payload, OCPlayPayload{Card: "S9"}) {
		t.Fatalf("고른 수 = %+v, want S9", payload)
	}
	if again := brain.decide(wire(0)); again != nil {
		t.Fatalf("같은 차례에 두 번 응답했다: %+v", again)
	}
	// 종료·오류 등 다른 메시지에는 반응하지 않는다
	if r := brain.decide(OCMessage{Type: OCMsgEvent}); r != nil {
		t.Fatalf("이벤트에 응답했다: %+v", r)
	}
}
