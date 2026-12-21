package server

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// rvTestClient 공용 testConn 에 게임 메시지 타입의 waitFor 를 얹은 래퍼
type rvTestClient struct {
	testConn[RVMessage]
}

func newRVTestServer(t *testing.T, grace time.Duration) (*RVHub, string, func()) {
	t.Helper()
	hub := NewRVHub()
	hub.grace = grace
	go hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeRVWs(hub, w, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return hub, wsURL, ts.Close
}

func rvDial(t *testing.T, url string) *rvTestClient {
	t.Helper()
	return &rvTestClient{dialWS[RVMessage](t, url)}
}

// waitFor 지정한 타입의 메시지가 올 때까지 읽는다 (다른 타입은 건너뜀)
func (c *rvTestClient) waitFor(t *testing.T, msgType RVMessageType) RVMessage {
	t.Helper()
	return c.waitMatch(t, string(msgType), func(m RVMessage) bool { return m.Type == msgType })
}

// waitEvent 지정한 kind 의 이벤트가 올 때까지 읽는다
func (c *rvTestClient) waitEvent(t *testing.T, kind string) map[string]interface{} {
	t.Helper()
	msg := c.waitMatch(t, "rv_event/"+kind, func(m RVMessage) bool {
		if m.Type != RVMsgEvent {
			return false
		}
		p, ok := m.Payload.(map[string]interface{})
		return ok && p["kind"] == kind
	})
	return asPayloadMap(t, msg.Payload)
}

func rvPayloadMap(t *testing.T, msg RVMessage) map[string]interface{} {
	t.Helper()
	return asPayloadMap(t, msg.Payload)
}

// startRVGame 2인 입장 → play 진입. 각자의 세션과 첫 스냅샷을 반환.
func startRVGame(t *testing.T, url string) ([]*rvTestClient, []string, []map[string]interface{}) {
	t.Helper()
	clients := []*rvTestClient{rvDial(t, url), rvDial(t, url)}
	sessions := make([]string, 2)
	for i, c := range clients {
		c.send(t, RVMessage{Type: RVMsgJoinGame, Payload: RVJoinGamePayload{PlayerName: string(rune('A' + i))}})
		joined := rvPayloadMap(t, c.waitFor(t, RVMsgPlayerJoined))
		sessions[i] = joined["sessionId"].(string)
	}

	states := make([]map[string]interface{}, 2)
	for i, c := range clients {
		states[i] = rvPayloadMap(t, c.waitFor(t, RVMsgGameState))
	}
	return clients, sessions, states
}

// rvBlackIdx yourColor 가 black 인 클라이언트 인덱스
func rvBlackIdx(t *testing.T, states []map[string]interface{}) int {
	t.Helper()
	for i, s := range states {
		if s["yourColor"] == string(RVBlack) {
			return i
		}
	}
	t.Fatal("흑 클라이언트를 찾을 수 없다")
	return -1
}

// rvWireCells 스냅샷의 {row,col}[] 필드를 읽는다. 키가 없거나 null 이면 실패.
func rvWireCells(t *testing.T, state map[string]interface{}, key string) []RVCell {
	t.Helper()
	raw, ok := state[key]
	if !ok || raw == nil {
		t.Fatalf("%s = %v, want 배열 (null·생략 금지)", key, raw)
	}
	list := raw.([]interface{})
	cells := []RVCell{}
	for _, item := range list {
		m := item.(map[string]interface{})
		cells = append(cells, RVCell{Row: int(m["row"].(float64)), Col: int(m["col"].(float64))})
	}
	return cells
}

func rvWireBoard(t *testing.T, state map[string]interface{}) RVBoard {
	t.Helper()
	var board RVBoard
	rows := state["board"].([]interface{})
	if len(rows) != RVBoardSize {
		t.Fatalf("판 행 %d개, want %d", len(rows), RVBoardSize)
	}
	for r, row := range rows {
		cells := row.([]interface{})
		if len(cells) != RVBoardSize {
			t.Fatalf("%d행 열 %d개, want %d", r, len(cells), RVBoardSize)
		}
		for c, v := range cells {
			board[r][c] = int(v.(float64))
		}
	}
	return board
}

// TestRVStateSnapshot 시작 스냅샷: 8×8 시작 배치, 흑 선공, 둘 곳 4칸, lastMove null
func TestRVStateSnapshot(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startRVGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()

	// 먼저 입장한 사람이 흑
	if states[0]["yourColor"] != string(RVBlack) || states[1]["yourColor"] != string(RVWhite) {
		t.Fatalf("돌 색 = %v / %v, want black / white", states[0]["yourColor"], states[1]["yourColor"])
	}
	for i, state := range states {
		if state["currentColor"] != string(RVBlack) {
			t.Fatalf("클라 %d: currentColor = %v, want black", i, state["currentColor"])
		}
		if state["blackName"] != "A" || state["whiteName"] != "B" {
			t.Fatalf("클라 %d: 이름 = %v / %v", i, state["blackName"], state["whiteName"])
		}
		if state["gameId"] == "" {
			t.Fatalf("클라 %d: gameId 가 비어 있다", i)
		}
		if state["moveCount"].(float64) != 0 {
			t.Fatalf("클라 %d: moveCount = %v, want 0", i, state["moveCount"])
		}
		if state["blackCount"].(float64) != 2 || state["whiteCount"].(float64) != 2 {
			t.Fatalf("클라 %d: 돌 수 = %v 대 %v, want 2 대 2", i, state["blackCount"], state["whiteCount"])
		}
		lastMove, ok := state["lastMove"]
		if !ok || lastMove != nil {
			t.Fatalf("클라 %d: lastMove = %v, want null (키 생략 금지)", i, lastMove)
		}
		if flipped := rvWireCells(t, state, "lastFlipped"); len(flipped) != 0 {
			t.Fatalf("클라 %d: lastFlipped = %v, want []", i, flipped)
		}
		if state["opponentConnected"] != true {
			t.Fatalf("클라 %d: opponentConnected = %v", i, state["opponentConnected"])
		}
		if board := rvWireBoard(t, state); board != rvInitialBoard() {
			t.Fatalf("클라 %d: 시작 판이 다르다: %v", i, board)
		}
		// 둘 곳은 양쪽에 같은 값 (지금 둘 색인 흑 기준)
		assertRVCells(t, "legalMoves", rvWireCells(t, state, "legalMoves"),
			[]RVCell{{2, 3}, {3, 2}, {4, 5}, {5, 4}})
	}
}

// TestRVMoveAndRejoin 수 이벤트·상태 반영, 거부되는 수, 재접속 복원 검증
func TestRVMoveAndRejoin(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, sessions, states := startRVGame(t, url)
	black := rvBlackIdx(t, states)
	white := 1 - black
	defer clients[black].conn.Close()

	// 차례가 아닌 백, 뒤집을 돌이 없는 칸의 흑은 거부된다
	clients[white].send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: 2, Col: 4}})
	if errMsg := rvPayloadMap(t, clients[white].waitFor(t, RVMsgError)); errMsg["message"] == "" {
		t.Fatal("차례 아님 오류에 message 가 없다")
	}
	clients[black].send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: 0, Col: 0}})
	if errMsg := rvPayloadMap(t, clients[black].waitFor(t, RVMsgError)); errMsg["message"] == "" {
		t.Fatal("둘 수 없는 칸 오류에 message 가 없다")
	}

	clients[black].send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: 2, Col: 3}})
	for _, c := range clients {
		ev := rvPayloadMap(t, c.waitFor(t, RVMsgEvent))
		if ev["kind"] != "placed" || ev["seat"] != string(RVBlack) {
			t.Fatalf("이벤트 = %v, want placed/black", ev)
		}
		if ev["name"] == "" || ev["message"] == "" {
			t.Fatalf("이벤트에 name·message 가 없다: %v", ev)
		}
		state := rvPayloadMap(t, c.waitFor(t, RVMsgGameState))
		board := rvWireBoard(t, state)
		if board[2][3] != 1 || board[3][3] != 1 {
			t.Fatalf("놓은 돌·뒤집힌 돌이 판에 반영되지 않음: %v", board)
		}
		// 거부된 두 수는 세지 않는다
		if state["moveCount"].(float64) != 1 || state["currentColor"] != string(RVWhite) {
			t.Fatalf("수 뒤 상태 이상: moveCount=%v current=%v", state["moveCount"], state["currentColor"])
		}
		if state["blackCount"].(float64) != 4 || state["whiteCount"].(float64) != 1 {
			t.Fatalf("돌 수 = %v 대 %v, want 4 대 1", state["blackCount"], state["whiteCount"])
		}
		lastMove := state["lastMove"].(map[string]interface{})
		if lastMove["row"].(float64) != 2 || lastMove["col"].(float64) != 3 {
			t.Fatalf("lastMove = %v, want (2,3)", lastMove)
		}
		assertRVCells(t, "lastFlipped", rvWireCells(t, state, "lastFlipped"), []RVCell{{3, 3}})
		// 이제 백이 둘 차례 — 둘 곳은 백 기준
		assertRVCells(t, "legalMoves", rvWireCells(t, state, "legalMoves"),
			[]RVCell{{2, 2}, {2, 4}, {4, 2}})
	}

	// 백이 끊고 재접속 → 수가 반영된 스냅샷 복원
	clients[white].conn.Close()
	disc := rvPayloadMap(t, clients[black].waitFor(t, RVMsgOpponentDisconnected))
	if disc["graceSeconds"] == nil {
		t.Fatalf("끊김 알림에 graceSeconds 가 없다: %v", disc)
	}

	rejoined := rvDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, RVMessage{Type: RVMsgRejoinGame, Payload: RVRejoinGamePayload{SessionID: sessions[white]}})
	clients[black].waitFor(t, RVMsgOpponentReconnected)

	state := rvPayloadMap(t, rejoined.waitFor(t, RVMsgGameState))
	if state["yourColor"] != string(RVWhite) {
		t.Fatalf("복원 yourColor = %v, want white", state["yourColor"])
	}
	if board := rvWireBoard(t, state); board[2][3] != 1 || board[3][3] != 1 {
		t.Fatalf("복원 스냅샷에 수가 없다: %v", board)
	}
	if len(rvWireCells(t, state, "legalMoves")) != 3 || len(rvWireCells(t, state, "lastFlipped")) != 1 {
		t.Fatalf("복원 스냅샷의 legalMoves·lastFlipped 이상: %v", state)
	}

	// 재접속한 백이 이어서 둘 수 있다
	rejoined.send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: 2, Col: 2}})
	next := rvPayloadMap(t, clients[black].waitFor(t, RVMsgGameState))
	if next["moveCount"].(float64) != 2 || next["currentColor"] != string(RVBlack) {
		t.Fatalf("재접속 뒤 수가 반영되지 않음: %v", next)
	}

	// 없는 세션으로 재접속하면 만료 통보
	stranger := rvDial(t, url)
	defer stranger.conn.Close()
	stranger.send(t, RVMessage{Type: RVMsgRejoinGame, Payload: RVRejoinGamePayload{SessionID: "없는-세션"}})
	stranger.waitFor(t, RVMsgSessionExpired)
}

// rvScriptedMove 미리 구한 대국의 한 수
type rvScriptedMove struct {
	color  RVColor
	cell   RVCell
	passed RVColor // 이 수 뒤에 패스한 색 ("" 이면 없음)
}

// rvScriptWithPass 패스가 한 번 이상 나오는 무작위 대국 한 판을 순수 로직으로 구한다
func rvScriptWithPass(t *testing.T) ([]rvScriptedMove, *RVGame) {
	t.Helper()
	for seed := int64(1); seed < 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		g := NewRVGame("script")
		g.AddPlayer("A")
		g.AddPlayer("B")
		g.Start()
		script := []rvScriptedMove{}
		passes := 0
		for g.Phase == RVPhasePlay {
			color := g.CurrentColor
			moves := g.LegalMoves()
			m := moves[rng.Intn(len(moves))]
			if err := g.Place(color, m.Row, m.Col); err != nil {
				t.Fatalf("대본 생성 실패: %v", err)
			}
			if g.LastPassed != "" {
				passes++
			}
			script = append(script, rvScriptedMove{color: color, cell: m, passed: g.LastPassed})
		}
		if passes > 0 && g.Winner != "" {
			return script, g
		}
	}
	t.Fatal("패스가 나오는 대국을 찾지 못했다")
	return nil, nil
}

// TestRVPassGameOverAndRematch 한 판을 끝까지: 패스 이벤트, 종료 통보(돌 수), 재대결 재시작
func TestRVPassGameOverAndRematch(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startRVGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	black := rvBlackIdx(t, states)
	white := 1 - black
	idxOf := map[RVColor]int{RVBlack: black, RVWhite: white}

	script, final := rvScriptWithPass(t)
	passSeen := 0
	for n, m := range script {
		last := n == len(script)-1
		clients[idxOf[m.color]].send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: m.cell.Row, Col: m.cell.Col}})
		for _, c := range clients {
			if m.passed != "" {
				ev := c.waitEvent(t, "passed")
				if ev["seat"] != string(m.passed) {
					t.Fatalf("%d번째 수: passed seat = %v, want %v", n, ev["seat"], m.passed)
				}
				wantMsg := "백은 둘 곳이 없어 차례를 넘깁니다"
				if m.passed == RVBlack {
					wantMsg = "흑은 둘 곳이 없어 차례를 넘깁니다"
				}
				if ev["name"] == "" || ev["message"] != wantMsg {
					t.Fatalf("passed 이벤트 = %v, want message %q", ev, wantMsg)
				}
				passSeen++
			}
			// 순서 보장: 양쪽 모두 상태 반영을 확인한 뒤 다음 수
			state := rvPayloadMap(t, c.waitFor(t, RVMsgGameState))
			if int(state["moveCount"].(float64)) != n+1 {
				t.Fatalf("%d번째 수: moveCount = %v", n, state["moveCount"])
			}
			legal := rvWireCells(t, state, "legalMoves")
			switch {
			case last:
				if state["currentColor"] != "" || len(legal) != 0 {
					t.Fatalf("종료 스냅샷: currentColor=%v legalMoves=%v, want 빈 값", state["currentColor"], legal)
				}
			case m.passed != "":
				// 패스 뒤에는 방금 둔 색이 다시 둔다
				if state["currentColor"] != string(m.color) || len(legal) == 0 {
					t.Fatalf("%d번째 수(패스): currentColor=%v legalMoves=%v", n, state["currentColor"], legal)
				}
			default:
				if state["currentColor"] != string(rvOther(m.color)) || len(legal) == 0 {
					t.Fatalf("%d번째 수: currentColor=%v legalMoves=%v", n, state["currentColor"], legal)
				}
			}
		}
	}
	if passSeen == 0 {
		t.Fatal("패스 이벤트를 한 번도 확인하지 못했다")
	}

	finalBlack, finalWhite := rvCount(&final.Board)
	winnerName := states[black]["blackName"]
	if final.Winner == RVWhite {
		winnerName = states[black]["whiteName"]
	}
	for _, c := range clients {
		over := rvPayloadMap(t, c.waitFor(t, RVMsgGameOver))
		if over["winner"] != string(final.Winner) || over["reason"] != "count" {
			t.Fatalf("game_over = %v, want %v/count", over, final.Winner)
		}
		if over["winnerName"] != winnerName {
			t.Fatalf("winnerName = %v, want %v", over["winnerName"], winnerName)
		}
		if int(over["blackCount"].(float64)) != finalBlack || int(over["whiteCount"].(float64)) != finalWhite {
			t.Fatalf("돌 수 = %v 대 %v, want %d 대 %d", over["blackCount"], over["whiteCount"], finalBlack, finalWhite)
		}
	}

	// 종료 후 수는 거부된다
	clients[black].send(t, RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: 0, Col: 0}})
	clients[black].waitFor(t, RVMsgError)

	// 재대결: 흑 신청 → 백에게 offer, 백 신청 → 같은 방에서 재시작
	clients[black].send(t, RVMessage{Type: RVMsgRematch})
	clients[white].waitFor(t, RVMsgRematchOffer)
	clients[white].send(t, RVMessage{Type: RVMsgRematch})

	for _, c := range clients {
		c.waitFor(t, RVMsgPlayerJoined)
		state := rvPayloadMap(t, c.waitFor(t, RVMsgGameState))
		if state["moveCount"].(float64) != 0 {
			t.Fatalf("재대결 스냅샷 moveCount = %v, want 0", state["moveCount"])
		}
		if state["currentColor"] != string(RVBlack) {
			t.Fatalf("재대결 선공 = %v, want black", state["currentColor"])
		}
		if board := rvWireBoard(t, state); board != rvInitialBoard() {
			t.Fatalf("재대결 판이 시작 배치가 아니다: %v", board)
		}
		if len(rvWireCells(t, state, "legalMoves")) != 4 || len(rvWireCells(t, state, "lastFlipped")) != 0 {
			t.Fatalf("재대결 스냅샷의 legalMoves·lastFlipped 이상: %v", state)
		}
	}
}

// TestRVForfeitOnGraceExpiry 유예 안에 돌아오지 않으면 남은 쪽의 몰수승
func TestRVForfeitOnGraceExpiry(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, 150*time.Millisecond)
	defer cleanup()

	clients, sessions, states := startRVGame(t, url)
	black := rvBlackIdx(t, states)
	white := 1 - black
	defer clients[black].conn.Close()

	clients[white].conn.Close()
	clients[black].waitFor(t, RVMsgOpponentDisconnected)

	over := rvPayloadMap(t, clients[black].waitFor(t, RVMsgGameOver))
	if over["winner"] != string(RVBlack) || over["reason"] != "forfeit" {
		t.Fatalf("game_over = %v, want black/forfeit", over)
	}
	if over["winnerName"] != states[black]["blackName"] {
		t.Fatalf("winnerName = %v", over["winnerName"])
	}
	if over["blackCount"].(float64) != 2 || over["whiteCount"].(float64) != 2 {
		t.Fatalf("몰수 종료의 돌 수 = %v 대 %v, want 2 대 2", over["blackCount"], over["whiteCount"])
	}
	clients[black].waitFor(t, RVMsgSessionExpired)

	// 만료된 세션으로는 돌아올 수 없다
	late := rvDial(t, url)
	defer late.conn.Close()
	late.send(t, RVMessage{Type: RVMsgRejoinGame, Payload: RVRejoinGamePayload{SessionID: sessions[white]}})
	late.waitFor(t, RVMsgSessionExpired)
}

// TestRVVsBotCompletes 봇전 완주와 봇전 재대결 — 사람 자리도 같은 brain 이 대신 둔다
func TestRVVsBotCompletes(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	c := rvDial(t, url)
	defer c.conn.Close()
	c.send(t, RVMessage{Type: RVMsgJoinGame, Payload: RVJoinGamePayload{PlayerName: "사람", VsBot: true}})
	joined := rvPayloadMap(t, c.waitFor(t, RVMsgPlayerJoined))
	if joined["yourColor"] != string(RVBlack) {
		t.Fatalf("봇전 사람 색 = %v, want black(선공)", joined["yourColor"])
	}

	brain := newRVBrain(rand.New(rand.NewSource(42)))
	playToEnd := func() map[string]interface{} {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			msg := c.waitMatch(t, "봇전 진행", func(RVMessage) bool { return true })
			switch msg.Type {
			case RVMsgGameOver:
				return rvPayloadMap(t, msg)
			case RVMsgError:
				t.Fatalf("봇전 중 오류: %v", msg.Payload)
			case RVMsgGameState:
				state := rvPayloadMap(t, msg)
				if state["whiteName"] != botName {
					t.Fatalf("봇전 백 이름 = %v, want %v", state["whiteName"], botName)
				}
			}
			if reply := brain.decide(msg); reply != nil {
				c.send(t, *reply)
			}
		}
		t.Fatal("리버시 봇전이 30초 안에 끝나지 않았다")
		return nil
	}

	over := playToEnd()
	if reason := over["reason"]; reason != "count" && reason != "draw" {
		t.Fatalf("봇전 종료 사유 = %v", reason)
	}
	total := over["blackCount"].(float64) + over["whiteCount"].(float64)
	if total < 4 || total > RVBoardSize*RVBoardSize {
		t.Fatalf("봇전 최종 돌 수 합 = %v", total)
	}

	// 봇전 재대결은 신청 즉시 다시 시작한다
	c.send(t, RVMessage{Type: RVMsgRematch})
	rejoined := rvPayloadMap(t, c.waitFor(t, RVMsgPlayerJoined))
	if rejoined["yourColor"] != string(RVBlack) {
		t.Fatalf("봇전 재대결 사람 색 = %v, want black", rejoined["yourColor"])
	}
	playToEnd()
}
