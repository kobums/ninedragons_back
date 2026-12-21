package server

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ckTestClient 공용 testConn 에 게임 메시지 타입의 waitFor 를 얹은 래퍼
type ckTestClient struct {
	testConn[CKMessage]
}

func newCKTestServer(t *testing.T, grace time.Duration) (*CKHub, string, func()) {
	t.Helper()
	hub := NewCKHub()
	hub.grace = grace
	go hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeCKWs(hub, w, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return hub, wsURL, ts.Close
}

func ckDial(t *testing.T, url string) *ckTestClient {
	t.Helper()
	return &ckTestClient{dialWS[CKMessage](t, url)}
}

// waitFor 지정한 타입의 메시지가 올 때까지 읽는다 (다른 타입은 건너뜀)
func (c *ckTestClient) waitFor(t *testing.T, msgType CKMessageType) CKMessage {
	t.Helper()
	return c.waitMatch(t, string(msgType), func(m CKMessage) bool { return m.Type == msgType })
}

func ckPayloadMap(t *testing.T, msg CKMessage) map[string]interface{} {
	t.Helper()
	return asPayloadMap(t, msg.Payload)
}

// startCKGame 2인 입장 → play 진입. 각자의 세션과 첫 스냅샷(메시지째)을 반환.
func startCKGame(t *testing.T, url string) ([]*ckTestClient, []string, []CKMessage) {
	t.Helper()
	clients := []*ckTestClient{ckDial(t, url), ckDial(t, url)}
	sessions := make([]string, 2)
	for i, c := range clients {
		c.send(t, CKMessage{Type: CKMsgJoinGame, Payload: CKJoinGamePayload{PlayerName: string(rune('A' + i))}})
		joined := ckPayloadMap(t, c.waitFor(t, CKMsgPlayerJoined))
		sessions[i] = joined["sessionId"].(string)
	}

	states := make([]CKMessage, 2)
	for i, c := range clients {
		states[i] = c.waitFor(t, CKMsgGameState)
	}
	return clients, sessions, states
}

// ckBlackIdx yourColor 가 black 인 클라이언트 인덱스
func ckBlackIdx(t *testing.T, states []CKMessage) int {
	t.Helper()
	for i, s := range states {
		if ckPayloadMap(t, s)["yourColor"] == string(CKBlack) {
			return i
		}
	}
	t.Fatal("흑 클라이언트를 찾을 수 없다")
	return -1
}

func ckSendMove(t *testing.T, c *ckTestClient, from CKCell, path []CKCell) {
	t.Helper()
	c.send(t, CKMessage{Type: CKMsgMove, Payload: CKMovePayload{From: from, Path: path}})
}

// ckWireCell JSON 좌표 → CKCell
func ckWireCell(t *testing.T, v interface{}) CKCell {
	t.Helper()
	m, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("좌표가 객체가 아니다: %#v", v)
	}
	return CKCell{Row: int(m["row"].(float64)), Col: int(m["col"].(float64))}
}

// ckWireCells JSON 좌표 배열 → []CKCell. null 이면 실패 (항상 배열이어야 한다)
func ckWireCells(t *testing.T, v interface{}) []CKCell {
	t.Helper()
	list, ok := v.([]interface{})
	if !ok {
		t.Fatalf("좌표 목록이 배열이 아니다: %#v", v)
	}
	cells := []CKCell{}
	for _, item := range list {
		cells = append(cells, ckWireCell(t, item))
	}
	return cells
}

// ckWireMoves 스냅샷의 legalMoves → []CKMove
func ckWireMoves(t *testing.T, state map[string]interface{}) []CKMove {
	t.Helper()
	list, ok := state["legalMoves"].([]interface{})
	if !ok {
		t.Fatalf("legalMoves 가 배열이 아니다: %#v", state["legalMoves"])
	}
	moves := []CKMove{}
	for _, item := range list {
		m := item.(map[string]interface{})
		moves = append(moves, CKMove{
			From:     ckWireCell(t, m["from"]),
			Path:     ckWireCells(t, m["path"]),
			Captures: ckWireCells(t, m["captures"]),
		})
	}
	return moves
}

func ckWireBoardAt(state map[string]interface{}, row, col int) int {
	return int(state["board"].([]interface{})[row].([]interface{})[col].(float64))
}

// TestCKStateSnapshot 시작 스냅샷: 8×8 판, 흑 선공, 합법 수 7가지, lastMove null
func TestCKStateSnapshot(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, stateMsgs := startCKGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()

	states := []map[string]interface{}{ckPayloadMap(t, stateMsgs[0]), ckPayloadMap(t, stateMsgs[1])}
	if states[0]["yourColor"] == states[1]["yourColor"] {
		t.Fatal("두 클라이언트의 색이 같다")
	}
	// 먼저 입장한 사람이 흑
	if states[0]["yourColor"] != string(CKBlack) {
		t.Fatalf("먼저 입장한 사람의 색 = %v, want black", states[0]["yourColor"])
	}
	for i, state := range states {
		if state["currentColor"] != string(CKBlack) {
			t.Fatalf("클라 %d: currentColor = %v, want black", i, state["currentColor"])
		}
		if state["blackName"] == "" || state["whiteName"] == "" {
			t.Fatalf("클라 %d: 이름이 비어 있다", i)
		}
		if state["moveCount"].(float64) != 0 || state["quietMoves"].(float64) != 0 {
			t.Fatalf("클라 %d: moveCount=%v quietMoves=%v, want 0", i, state["moveCount"], state["quietMoves"])
		}
		if state["drawAt"].(float64) != CKDrawAt {
			t.Fatalf("클라 %d: drawAt = %v, want %d", i, state["drawAt"], CKDrawAt)
		}
		if state["blackCount"].(float64) != 12 || state["whiteCount"].(float64) != 12 {
			t.Fatalf("클라 %d: 말 수 = %v/%v, want 12/12", i, state["blackCount"], state["whiteCount"])
		}
		if state["mustCapture"] != false {
			t.Fatalf("클라 %d: mustCapture = %v, want false", i, state["mustCapture"])
		}
		lastMove, ok := state["lastMove"]
		if !ok || lastMove != nil {
			t.Fatalf("클라 %d: lastMove = %v, want null (키 생략 금지)", i, lastMove)
		}
		if state["opponentConnected"] != true {
			t.Fatalf("클라 %d: opponentConnected = %v", i, state["opponentConnected"])
		}

		board := state["board"].([]interface{})
		if len(board) != CKBoardSize {
			t.Fatalf("클라 %d: 보드 행 %d개, want %d", i, len(board), CKBoardSize)
		}
		initial := ckInitialBoard()
		for r, row := range board {
			cells := row.([]interface{})
			if len(cells) != CKBoardSize {
				t.Fatalf("클라 %d: %d행 열 %d개, want %d", i, r, len(cells), CKBoardSize)
			}
			for c, v := range cells {
				// 좌표는 회전하지 않은 절대 좌표 — 백에게도 같은 판이 간다
				if int(v.(float64)) != initial[r][c] {
					t.Fatalf("클라 %d: 시작 보드 (%d,%d) = %v, want %d", i, r, c, v, initial[r][c])
				}
			}
		}

		// 합법 수는 차례인 흑의 것이 양쪽에 똑같이 실린다
		moves := ckWireMoves(t, state)
		if len(moves) != 7 {
			t.Fatalf("클라 %d: legalMoves %d개, want 7", i, len(moves))
		}
		for _, m := range moves {
			if m.From.Row != 5 || len(m.Path) != 1 || len(m.Captures) != 0 {
				t.Fatalf("클라 %d: 시작 합법 수가 이상하다: %+v", i, m)
			}
		}
	}
}

// TestCKMoveCaptureAndRejoin 이동·잡기 강제·이벤트·오류와 재접속 복원 검증
func TestCKMoveCaptureAndRejoin(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, sessions, states := startCKGame(t, url)
	black := ckBlackIdx(t, states)
	white := 1 - black
	defer clients[black].conn.Close()

	// 흑 일반 이동
	ckSendMove(t, clients[black], CKCell{5, 2}, ckCells(4, 3))
	for _, c := range clients {
		ev := ckPayloadMap(t, c.waitFor(t, CKMsgEvent))
		if ev["kind"] != "moved" || ev["seat"] != string(CKBlack) {
			t.Fatalf("이벤트 = %v, want moved/black", ev)
		}
		if ev["name"] == "" || ev["message"] == "" {
			t.Fatalf("이벤트에 name·message 가 없다: %v", ev)
		}
		state := ckPayloadMap(t, c.waitFor(t, CKMsgGameState))
		if ckWireBoardAt(state, 4, 3) != CKBlackMan || ckWireBoardAt(state, 5, 2) != CKEmpty {
			t.Fatal("이동이 보드에 반영되지 않았다")
		}
		if state["moveCount"].(float64) != 1 || state["currentColor"] != string(CKWhite) {
			t.Fatalf("이동 후 상태 이상: moveCount=%v current=%v", state["moveCount"], state["currentColor"])
		}
		lastMove := state["lastMove"].(map[string]interface{})
		if ckWireCell(t, lastMove["from"]) != (CKCell{5, 2}) ||
			!ckSameCells(ckWireCells(t, lastMove["path"]), ckCells(4, 3)) ||
			len(ckWireCells(t, lastMove["captures"])) != 0 {
			t.Fatalf("lastMove = %v", lastMove)
		}
		// 이제 합법 수는 백의 것
		for _, m := range ckWireMoves(t, state) {
			if m.From.Row != 2 {
				t.Fatalf("백 차례의 합법 수가 아니다: %+v", m)
			}
		}
	}

	// 차례가 아닌 흑의 수는 거부
	ckSendMove(t, clients[black], CKCell{5, 0}, ckCells(4, 1))
	clients[black].waitFor(t, CKMsgError)

	// 백이 (3,4) 로 나와 흑에게 잡을 거리를 준다
	ckSendMove(t, clients[white], CKCell{2, 5}, ckCells(3, 4))
	for _, c := range clients {
		state := ckPayloadMap(t, c.waitFor(t, CKMsgGameState))
		if state["mustCapture"] != true {
			t.Fatalf("mustCapture = %v, want true", state["mustCapture"])
		}
		moves := ckWireMoves(t, state)
		if len(moves) != 1 || moves[0].From != (CKCell{4, 3}) ||
			!ckSameCells(moves[0].Path, ckCells(2, 5)) || !ckSameCells(moves[0].Captures, ckCells(3, 4)) {
			t.Fatalf("잡기 강제 합법 수 = %+v", moves)
		}
	}

	// 잡을 수 있는데 일반 이동을 보내면 오류, 상태는 그대로
	ckSendMove(t, clients[black], CKCell{5, 0}, ckCells(4, 1))
	errPayload := ckPayloadMap(t, clients[black].waitFor(t, CKMsgError))
	if errPayload["message"] == "" {
		t.Fatal("오류 메시지가 비어 있다")
	}

	// 흑이 잡는다
	ckSendMove(t, clients[black], CKCell{4, 3}, ckCells(2, 5))
	for _, c := range clients {
		ev := ckPayloadMap(t, c.waitFor(t, CKMsgEvent))
		if ev["kind"] != "captured" || ev["seat"] != string(CKBlack) {
			t.Fatalf("이벤트 = %v, want captured/black", ev)
		}
		if !strings.Contains(ev["message"].(string), "말 1개를 잡았습니다") {
			t.Fatalf("잡기 문구 = %v", ev["message"])
		}
		state := ckPayloadMap(t, c.waitFor(t, CKMsgGameState))
		if state["whiteCount"].(float64) != 11 || state["blackCount"].(float64) != 12 {
			t.Fatalf("말 수 = %v/%v, want 12/11", state["blackCount"], state["whiteCount"])
		}
		if state["moveCount"].(float64) != 3 {
			t.Fatalf("moveCount = %v, want 3 (거부된 수가 세어졌다)", state["moveCount"])
		}
		if ckWireBoardAt(state, 3, 4) != CKEmpty || ckWireBoardAt(state, 2, 5) != CKBlackMan {
			t.Fatal("잡기가 보드에 반영되지 않았다")
		}
		lastMove := state["lastMove"].(map[string]interface{})
		if !ckSameCells(ckWireCells(t, lastMove["captures"]), ckCells(3, 4)) {
			t.Fatalf("lastMove.captures = %v", lastMove["captures"])
		}
		// 백은 (1,4) 나 (1,6) 으로 되잡아야 한다
		if state["mustCapture"] != true || len(ckWireMoves(t, state)) != 2 {
			t.Fatalf("백의 되잡기: mustCapture=%v legalMoves=%+v", state["mustCapture"], ckWireMoves(t, state))
		}
	}

	// 백이 끊고 재접속 → 같은 스냅샷 복원
	clients[white].conn.Close()
	clients[black].waitFor(t, CKMsgOpponentDisconnected)

	rejoined := ckDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, CKMessage{Type: CKMsgRejoinGame, Payload: CKRejoinGamePayload{SessionID: sessions[white]}})
	clients[black].waitFor(t, CKMsgOpponentReconnected)

	state := ckPayloadMap(t, rejoined.waitFor(t, CKMsgGameState))
	if state["yourColor"] != string(CKWhite) || state["currentColor"] != string(CKWhite) {
		t.Fatalf("복원 yourColor=%v currentColor=%v, want white/white", state["yourColor"], state["currentColor"])
	}
	if ckWireBoardAt(state, 2, 5) != CKBlackMan || state["whiteCount"].(float64) != 11 {
		t.Fatal("복원 스냅샷에 잡기가 반영되지 않았다")
	}
	if len(ckWireMoves(t, state)) != 2 {
		t.Fatalf("복원 스냅샷의 합법 수 = %+v", ckWireMoves(t, state))
	}

	// 재접속한 백이 되잡는다
	ckSendMove(t, rejoined, CKCell{1, 6}, ckCells(3, 4))
	ev := ckPayloadMap(t, rejoined.waitFor(t, CKMsgEvent))
	if ev["kind"] != "captured" || ev["seat"] != string(CKWhite) {
		t.Fatalf("이벤트 = %v, want captured/white", ev)
	}
}

// TestCKFullGameAndRematch 두 사람 자리를 brain 이 대신 둬 끝까지 간 뒤
// 종료 통보와 재대결 재시작을 검증한다
func TestCKFullGameAndRematch(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startCKGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	black := ckBlackIdx(t, states)
	white := 1 - black
	names := ckPayloadMap(t, states[black])

	brain := newCKBrain(rand.New(rand.NewSource(11)))
	current := states
	kinds := map[string]bool{}
	for plies := 0; ; plies++ {
		if plies > 1000 {
			t.Fatal("1000수가 넘도록 끝나지 않았다")
		}
		turn := ckPayloadMap(t, current[black])["currentColor"]
		if turn == "" {
			break // 종료 스냅샷
		}
		mover := black
		if turn == string(CKWhite) {
			mover = white
		}
		reply := brain.decide(current[mover])
		if reply == nil {
			t.Fatalf("%v 차례인데 brain 이 수를 내지 않았다", turn)
		}
		clients[mover].send(t, *reply)

		for i, c := range clients {
			ev := ckPayloadMap(t, c.waitFor(t, CKMsgEvent))
			kinds[ev["kind"].(string)] = true
			if ev["seat"] != turn || ev["message"] == "" {
				t.Fatalf("이벤트 = %v, want seat %v 와 문구", ev, turn)
			}
			current[i] = c.waitFor(t, CKMsgGameState)
		}
	}
	for _, kind := range []string{"moved", "captured", "crowned"} {
		if !kinds[kind] {
			t.Fatalf("한 판 동안 %s 이벤트가 한 번도 없었다 (본 것: %v)", kind, kinds)
		}
	}

	final := ckPayloadMap(t, current[black])
	if len(ckWireMoves(t, final)) != 0 || final["mustCapture"] != false {
		t.Fatalf("종료 스냅샷의 합법 수가 비어 있지 않다: %v", final["legalMoves"])
	}

	for _, c := range clients {
		over := ckPayloadMap(t, c.waitFor(t, CKMsgGameOver))
		reason := over["reason"]
		switch over["winner"] {
		case string(CKBlack):
			if over["winnerName"] != names["blackName"] {
				t.Fatalf("winnerName = %v, want %v", over["winnerName"], names["blackName"])
			}
		case string(CKWhite):
			if over["winnerName"] != names["whiteName"] {
				t.Fatalf("winnerName = %v, want %v", over["winnerName"], names["whiteName"])
			}
		case "":
			if reason != "draw" || over["winnerName"] != "" {
				t.Fatalf("무승부 game_over = %v", over)
			}
		default:
			t.Fatalf("winner = %v", over["winner"])
		}
		if reason != "capture_all" && reason != "no_moves" && reason != "draw" {
			t.Fatalf("reason = %v", reason)
		}
		if (reason == "draw") != (over["winner"] == "") {
			t.Fatalf("사유와 승자가 맞지 않는다: %v", over)
		}
		if over["blackCount"] != final["blackCount"] || over["whiteCount"] != final["whiteCount"] {
			t.Fatalf("game_over 말 수 %v/%v, 스냅샷 %v/%v",
				over["blackCount"], over["whiteCount"], final["blackCount"], final["whiteCount"])
		}
		if reason == "capture_all" && over["blackCount"].(float64) != 0 && over["whiteCount"].(float64) != 0 {
			t.Fatalf("capture_all 인데 양쪽 말이 남았다: %v", over)
		}
	}

	// 재대결: 흑 신청 → 백에게 offer, 백 신청 → 같은 방에서 재시작
	clients[black].send(t, CKMessage{Type: CKMsgRematch})
	clients[white].waitFor(t, CKMsgRematchOffer)
	clients[white].send(t, CKMessage{Type: CKMsgRematch})

	for _, c := range clients {
		c.waitFor(t, CKMsgPlayerJoined)
		state := ckPayloadMap(t, c.waitFor(t, CKMsgGameState))
		if state["moveCount"].(float64) != 0 || state["quietMoves"].(float64) != 0 {
			t.Fatalf("재대결 스냅샷 moveCount=%v quietMoves=%v, want 0", state["moveCount"], state["quietMoves"])
		}
		if state["currentColor"] != string(CKBlack) {
			t.Fatalf("재대결 선공 = %v, want black", state["currentColor"])
		}
		if state["blackCount"].(float64) != 12 || state["whiteCount"].(float64) != 12 {
			t.Fatalf("재대결 말 수 = %v/%v, want 12/12", state["blackCount"], state["whiteCount"])
		}
		if lastMove, ok := state["lastMove"]; !ok || lastMove != nil {
			t.Fatalf("재대결 lastMove = %v, want null", lastMove)
		}
		if len(ckWireMoves(t, state)) != 7 {
			t.Fatalf("재대결 합법 수 %d개, want 7", len(ckWireMoves(t, state)))
		}
	}
}

// TestCKForfeitOnGraceExpiry 유예 시간 안에 돌아오지 않으면 남은 쪽의 몰수승
func TestCKForfeitOnGraceExpiry(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, 150*time.Millisecond)
	defer cleanup()

	clients, _, states := startCKGame(t, url)
	black := ckBlackIdx(t, states)
	white := 1 - black
	defer clients[black].conn.Close()

	clients[white].conn.Close()
	clients[black].waitFor(t, CKMsgOpponentDisconnected)

	over := ckPayloadMap(t, clients[black].waitFor(t, CKMsgGameOver))
	if over["winner"] != string(CKBlack) || over["reason"] != "forfeit" {
		t.Fatalf("game_over = %v, want black/forfeit", over)
	}
	if over["blackCount"].(float64) != 12 || over["whiteCount"].(float64) != 12 {
		t.Fatalf("몰수 game_over 말 수 = %v/%v, want 12/12", over["blackCount"], over["whiteCount"])
	}
	clients[black].waitFor(t, CKMsgSessionExpired)
}

// TestCKVsBotCompletes 봇전 완주와 재대결. 사람 자리도 같은 brain 이 대신 둔다.
func TestCKVsBotCompletes(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	c := ckDial(t, url)
	defer c.conn.Close()
	c.send(t, CKMessage{Type: CKMsgJoinGame, Payload: CKJoinGamePayload{PlayerName: "사람", VsBot: true}})
	joined := ckPayloadMap(t, c.waitFor(t, CKMsgPlayerJoined))
	if joined["yourColor"] != string(CKBlack) {
		t.Fatalf("봇전 사람 색 = %v, want black(선공)", joined["yourColor"])
	}

	brain := newCKBrain(rand.New(rand.NewSource(42)))
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		msg := c.waitMatch(t, "봇전 진행", func(CKMessage) bool { return true })
		if msg.Type == CKMsgError {
			t.Fatalf("봇전 중 오류: %v", msg.Payload)
		}
		if msg.Type == CKMsgGameOver {
			over := ckPayloadMap(t, msg)
			if over["reason"] == "forfeit" {
				t.Fatalf("봇전이 몰수로 끝났다: %v", over)
			}

			// 봇전 재대결은 신청 즉시 같은 방에서 다시 시작한다 (사람이 다시 흑)
			c.send(t, CKMessage{Type: CKMsgRematch})
			rejoined := ckPayloadMap(t, c.waitFor(t, CKMsgPlayerJoined))
			if rejoined["yourColor"] != string(CKBlack) {
				t.Fatalf("봇전 재대결 사람 색 = %v, want black", rejoined["yourColor"])
			}
			state := ckPayloadMap(t, c.waitFor(t, CKMsgGameState))
			if state["moveCount"].(float64) != 0 || state["currentColor"] != string(CKBlack) {
				t.Fatalf("봇전 재대결 스냅샷 moveCount=%v current=%v", state["moveCount"], state["currentColor"])
			}
			return
		}
		if reply := brain.decide(msg); reply != nil {
			c.send(t, *reply)
		}
	}
	t.Fatal("체커 봇전이 30초 안에 끝나지 않았다")
}
