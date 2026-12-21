package server

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// smTestClient 공용 testConn 에 게임 메시지 타입의 waitFor 를 얹은 래퍼
type smTestClient struct {
	testConn[SMMessage]
}

func newSMTestServer(t *testing.T, grace time.Duration) (*SMHub, string, func()) {
	t.Helper()
	hub := NewSMHub()
	hub.grace = grace
	go hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeSMWs(hub, w, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return hub, wsURL, ts.Close
}

func smDial(t *testing.T, url string) *smTestClient {
	t.Helper()
	return &smTestClient{dialWS[SMMessage](t, url)}
}

// waitFor 지정한 타입의 메시지가 올 때까지 읽는다 (다른 타입은 건너뜀)
func (c *smTestClient) waitFor(t *testing.T, msgType SMMessageType) SMMessage {
	t.Helper()
	return c.waitMatch(t, string(msgType), func(m SMMessage) bool { return m.Type == msgType })
}

func smPayloadMap(t *testing.T, msg SMMessage) map[string]interface{} {
	t.Helper()
	return asPayloadMap(t, msg.Payload)
}

// startSMGame 2인 입장 → play 진입. 각자의 세션과 첫 스냅샷을 반환.
// 먼저 입장한 clients[0] 이 빨강(선공)이다.
func startSMGame(t *testing.T, url string) ([]*smTestClient, []string, []map[string]interface{}) {
	t.Helper()
	clients := []*smTestClient{smDial(t, url), smDial(t, url)}
	sessions := make([]string, 2)
	for i, c := range clients {
		c.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: string(rune('A' + i))}})
		joined := smPayloadMap(t, c.waitFor(t, SMMsgPlayerJoined))
		sessions[i] = joined["sessionId"].(string)
	}

	states := make([]map[string]interface{}, 2)
	for i, c := range clients {
		states[i] = smPayloadMap(t, c.waitFor(t, SMMsgGameState))
	}
	return clients, sessions, states
}

// smRedIdx yourColor 가 red 인 클라이언트 인덱스
func smRedIdx(t *testing.T, states []map[string]interface{}) int {
	t.Helper()
	for i, s := range states {
		if s["yourColor"] == string(SMRed) {
			return i
		}
	}
	t.Fatal("빨강 클라이언트를 찾을 수 없다")
	return -1
}

// smCellAt 스냅샷 판의 (row,col) 값
func smCellAt(state map[string]interface{}, row, col int) int {
	return int(state["board"].([]interface{})[row].([]interface{})[col].(float64))
}

// smLegalColsOf 스냅샷의 legalCols (null 이면 실패)
func smLegalColsOf(t *testing.T, state map[string]interface{}) []int {
	t.Helper()
	raw, ok := state["legalCols"].([]interface{})
	if !ok {
		t.Fatalf("legalCols = %#v, want 배열 (null·생략 금지)", state["legalCols"])
	}
	cols := make([]int, len(raw))
	for i, v := range raw {
		cols[i] = int(v.(float64))
	}
	return cols
}

// smMoveBoth 한 수를 보내고 양쪽이 스냅샷을 받을 때까지 기다린다. 양쪽 스냅샷을 돌려준다.
func smMoveBoth(t *testing.T, clients []*smTestClient, idx, col int) []map[string]interface{} {
	t.Helper()
	clients[idx].send(t, SMMessage{Type: SMMsgMove, Payload: SMMovePayload{Col: col}})
	states := make([]map[string]interface{}, len(clients))
	for i, c := range clients {
		states[i] = smPayloadMap(t, c.waitFor(t, SMMsgGameState))
	}
	return states
}

// TestSMStateSnapshot 시작 스냅샷: 6×7 빈 판, 빨강 선공, lastMove null, legalCols 0~6
func TestSMStateSnapshot(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startSMGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()

	if states[0]["yourColor"] != string(SMRed) || states[1]["yourColor"] != string(SMYellow) {
		t.Fatalf("색 배정 = %v / %v, want 먼저 입장한 쪽이 red", states[0]["yourColor"], states[1]["yourColor"])
	}
	for i, state := range states {
		if state["gameId"] == "" {
			t.Fatalf("클라 %d: gameId 가 비어 있다", i)
		}
		if state["currentColor"] != string(SMRed) {
			t.Fatalf("클라 %d: currentColor = %v, want red", i, state["currentColor"])
		}
		if state["redName"] != "A" || state["yellowName"] != "B" {
			t.Fatalf("클라 %d: 이름 = %v / %v, want A / B", i, state["redName"], state["yellowName"])
		}
		if state["moveCount"].(float64) != 0 {
			t.Fatalf("클라 %d: moveCount = %v, want 0", i, state["moveCount"])
		}
		lastMove, ok := state["lastMove"]
		if !ok || lastMove != nil {
			t.Fatalf("클라 %d: lastMove = %v, want null (키 생략 금지)", i, lastMove)
		}
		if state["opponentConnected"] != true {
			t.Fatalf("클라 %d: opponentConnected = %v", i, state["opponentConnected"])
		}
		board := state["board"].([]interface{})
		if len(board) != SMRows {
			t.Fatalf("클라 %d: 판 행 %d개, want %d", i, len(board), SMRows)
		}
		for r, row := range board {
			cells := row.([]interface{})
			if len(cells) != SMCols {
				t.Fatalf("클라 %d: %d행 열 %d개, want %d", i, r, len(cells), SMCols)
			}
			for c, v := range cells {
				if v.(float64) != 0 {
					t.Fatalf("클라 %d: 시작 판 (%d,%d) = %v, want 0", i, r, c, v)
				}
			}
		}
		cols := smLegalColsOf(t, state)
		if len(cols) != SMCols {
			t.Fatalf("클라 %d: legalCols = %v, want 0~6", i, cols)
		}
		for want, col := range cols {
			if col != want {
				t.Fatalf("클라 %d: legalCols = %v, want 오름차순 0~6", i, cols)
			}
		}
	}
}

// TestSMMoveAndRejoin 수 이벤트·상태 반영과 재접속 복원 검증
func TestSMMoveAndRejoin(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, sessions, states := startSMGame(t, url)
	red := smRedIdx(t, states)
	yellow := 1 - red
	defer clients[red].conn.Close()

	clients[red].send(t, SMMessage{Type: SMMsgMove, Payload: SMMovePayload{Col: 3}})
	for _, c := range clients {
		ev := smPayloadMap(t, c.waitFor(t, SMMsgEvent))
		if ev["kind"] != "placed" || ev["seat"] != string(SMRed) {
			t.Fatalf("이벤트 = %v, want placed/red", ev)
		}
		if ev["name"] == "" || ev["message"] == "" {
			t.Fatalf("이벤트에 name·message 가 없다: %v", ev)
		}
		state := smPayloadMap(t, c.waitFor(t, SMMsgGameState))
		if smCellAt(state, SMRows-1, 3) != 1 {
			t.Fatalf("돌이 바닥 칸에 반영되지 않음: %v", state["board"])
		}
		if state["moveCount"].(float64) != 1 || state["currentColor"] != string(SMYellow) {
			t.Fatalf("수를 둔 뒤 상태 이상: moveCount=%v current=%v", state["moveCount"], state["currentColor"])
		}
		lastMove := state["lastMove"].(map[string]interface{})
		if lastMove["row"].(float64) != SMRows-1 || lastMove["col"].(float64) != 3 {
			t.Fatalf("lastMove = %v, want (5,3)", lastMove)
		}
	}

	// 노랑이 끊고 재접속 → 수가 포함된 스냅샷 복원
	clients[yellow].conn.Close()
	clients[red].waitFor(t, SMMsgOpponentDisconnected)

	rejoined := smDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, SMMessage{Type: SMMsgRejoinGame, Payload: SMRejoinGamePayload{SessionID: sessions[yellow]}})
	clients[red].waitFor(t, SMMsgOpponentReconnected)

	state := smPayloadMap(t, rejoined.waitFor(t, SMMsgGameState))
	if state["yourColor"] != string(SMYellow) {
		t.Fatalf("복원 yourColor = %v, want yellow", state["yourColor"])
	}
	if smCellAt(state, SMRows-1, 3) != 1 || state["moveCount"].(float64) != 1 {
		t.Fatalf("복원 스냅샷에 수가 없다: %v", state["board"])
	}
	if state["opponentConnected"] != true {
		t.Fatalf("복원 opponentConnected = %v, want true", state["opponentConnected"])
	}

	// 재접속한 연결로 이어서 둘 수 있다
	rejoined.send(t, SMMessage{Type: SMMsgMove, Payload: SMMovePayload{Col: 3}})
	next := smPayloadMap(t, rejoined.waitFor(t, SMMsgGameState))
	if smCellAt(next, SMRows-2, 3) != 2 || next["moveCount"].(float64) != 2 {
		t.Fatalf("재접속 뒤 수가 반영되지 않음: %v", next["board"])
	}

	// 알 수 없는 세션으로 재접속하면 만료 통보
	stranger := smDial(t, url)
	defer stranger.conn.Close()
	stranger.send(t, SMMessage{Type: SMMsgRejoinGame, Payload: SMRejoinGamePayload{SessionID: "no-such-session"}})
	stranger.waitFor(t, SMMsgSessionExpired)
}

// TestSMRejectedMoves 거부 경로: 차례 아님·판 밖·col 누락·가득 찬 줄. 거부된 수는 상태를 바꾸지 않는다.
func TestSMRejectedMoves(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startSMGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	red := smRedIdx(t, states)
	yellow := 1 - red

	expectError := func(idx int, payload interface{}, why string) {
		t.Helper()
		clients[idx].send(t, SMMessage{Type: SMMsgMove, Payload: payload})
		errMsg := smPayloadMap(t, clients[idx].waitFor(t, SMMsgError))
		if errMsg["message"] == "" {
			t.Fatalf("%s: 오류 문구가 비어 있다", why)
		}
	}

	expectError(yellow, SMMovePayload{Col: 3}, "차례 아님")
	expectError(red, SMMovePayload{Col: -1}, "판 밖 (-1)")
	expectError(red, SMMovePayload{Col: SMCols}, "판 밖 (7)")
	expectError(red, map[string]interface{}{}, "col 누락")
	expectError(red, map[string]interface{}{"col": "3"}, "col 타입 오류")

	// 0번 줄을 번갈아 6개로 가득 채운다
	var last []map[string]interface{}
	for i := 0; i < SMRows; i++ {
		idx := red
		if i%2 == 1 {
			idx = yellow
		}
		last = smMoveBoth(t, clients, idx, 0)
	}
	// 거부된 수가 섞여 들지 않았다면 정확히 6수다
	if last[0]["moveCount"].(float64) != SMRows || last[0]["currentColor"] != string(SMRed) {
		t.Fatalf("6수 뒤 상태 이상: moveCount=%v current=%v", last[0]["moveCount"], last[0]["currentColor"])
	}
	cols := smLegalColsOf(t, last[0])
	if len(cols) != SMCols-1 || cols[0] != 1 {
		t.Fatalf("가득 찬 줄이 legalCols 에 남아 있다: %v", cols)
	}

	expectError(red, SMMovePayload{Col: 0}, "가득 찬 줄")

	after := smMoveBoth(t, clients, red, 1)
	if after[0]["moveCount"].(float64) != SMRows+1 {
		t.Fatalf("거부된 수가 반영됨: moveCount=%v, want %d", after[0]["moveCount"], SMRows+1)
	}
}

// TestSMWinAndRematch 사목 승리 통보(line 포함)와 재대결 재시작 검증
func TestSMWinAndRematch(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startSMGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	red := smRedIdx(t, states)
	yellow := 1 - red

	// 빨강 바닥 0~3 가로 넷, 노랑은 같은 줄 위에 얹는다
	moves := []struct{ idx, col int }{
		{red, 0}, {yellow, 0}, {red, 1}, {yellow, 1}, {red, 2}, {yellow, 2}, {red, 3},
	}
	var final []map[string]interface{}
	for _, m := range moves {
		// 순서 보장: 양쪽 모두 상태 반영을 확인한 뒤 다음 수
		final = smMoveBoth(t, clients, m.idx, m.col)
	}
	for i, state := range final {
		if state["currentColor"] != "" {
			t.Fatalf("클라 %d: 종료 스냅샷 currentColor = %v, want 빈 값", i, state["currentColor"])
		}
		if cols := smLegalColsOf(t, state); len(cols) != 0 {
			t.Fatalf("클라 %d: 종료 스냅샷 legalCols = %v, want []", i, cols)
		}
	}

	redName := states[red]["redName"]
	for _, c := range clients {
		ev := smPayloadMap(t, c.waitMatch(t, "sm_event(game_over)", func(m SMMessage) bool {
			if m.Type != SMMsgEvent {
				return false
			}
			p, ok := m.Payload.(map[string]interface{})
			return ok && p["kind"] == "game_over"
		}))
		if ev["seat"] != string(SMRed) || ev["name"] != redName {
			t.Fatalf("종료 이벤트 = %v, want seat red / name %v", ev, redName)
		}

		over := smPayloadMap(t, c.waitFor(t, SMMsgGameOver))
		if over["winner"] != string(SMRed) || over["reason"] != "four" {
			t.Fatalf("game_over = %v, want red/four", over)
		}
		if over["winnerName"] != redName {
			t.Fatalf("winnerName = %v, want %v", over["winnerName"], redName)
		}
		line := over["line"].([]interface{})
		if len(line) != SMConnect {
			t.Fatalf("이어진 줄 %d개, want %d: %v", len(line), SMConnect, line)
		}
		for i, raw := range line {
			cell := raw.(map[string]interface{})
			if cell["row"].(float64) != SMRows-1 || cell["col"].(float64) != float64(i) {
				t.Fatalf("이어진 줄[%d] = %v, want (5,%d)", i, cell, i)
			}
		}
	}

	// 끝난 판에는 둘 수 없다
	clients[yellow].send(t, SMMessage{Type: SMMsgMove, Payload: SMMovePayload{Col: 6}})
	clients[yellow].waitFor(t, SMMsgError)

	// 재대결: 빨강 신청 → 노랑에게 offer, 노랑 신청 → 같은 방에서 재시작
	clients[red].send(t, SMMessage{Type: SMMsgRematch})
	clients[yellow].waitFor(t, SMMsgRematchOffer)
	clients[yellow].send(t, SMMessage{Type: SMMsgRematch})

	colors := map[interface{}]bool{}
	for _, c := range clients {
		joined := smPayloadMap(t, c.waitFor(t, SMMsgPlayerJoined))
		state := smPayloadMap(t, c.waitFor(t, SMMsgGameState))
		if state["yourColor"] != joined["yourColor"] {
			t.Fatalf("재대결 색 불일치: joined=%v state=%v", joined["yourColor"], state["yourColor"])
		}
		colors[state["yourColor"]] = true
		if state["moveCount"].(float64) != 0 {
			t.Fatalf("재대결 스냅샷 moveCount = %v, want 0", state["moveCount"])
		}
		if state["currentColor"] != string(SMRed) {
			t.Fatalf("재대결 선공 = %v, want red", state["currentColor"])
		}
		if smCellAt(state, SMRows-1, 0) != 0 || len(smLegalColsOf(t, state)) != SMCols {
			t.Fatalf("재대결 판이 비어 있지 않다: %v", state["board"])
		}
		if lastMove, ok := state["lastMove"]; !ok || lastMove != nil {
			t.Fatalf("재대결 lastMove = %v, want null", lastMove)
		}
	}
	if !colors[string(SMRed)] || !colors[string(SMYellow)] {
		t.Fatalf("재대결 색이 둘로 나뉘지 않았다: %v", colors)
	}
}

// TestSMDrawOverWS 42칸을 넷 없이 채우면 무승부 통보 (winner "", line [])
func TestSMDrawOverWS(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	clients, _, states := startSMGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	red := smRedIdx(t, states)
	idxOf := map[int]int{1: red, 2: 1 - red}

	target := smDrawTarget()
	var board SMBoard
	stone := 1
	var final []map[string]interface{}
	for move := 0; move < SMMaxMoves; move++ {
		played := false
		for col := 0; col < SMCols; col++ {
			row := smDropRow(&board, col)
			if row < 0 || target[row][col] != stone {
				continue
			}
			board[row][col] = stone
			final = smMoveBoth(t, clients, idxOf[stone], col)
			played = true
			break
		}
		if !played {
			t.Fatalf("%d번째 수: 무늬에 맞는 줄이 없다", move)
		}
		stone = 3 - stone
	}
	if final[0]["moveCount"].(float64) != SMMaxMoves {
		t.Fatalf("moveCount = %v, want %d", final[0]["moveCount"], SMMaxMoves)
	}

	for _, c := range clients {
		ev := smPayloadMap(t, c.waitMatch(t, "sm_event(game_over)", func(m SMMessage) bool {
			if m.Type != SMMsgEvent {
				return false
			}
			p, ok := m.Payload.(map[string]interface{})
			return ok && p["kind"] == "game_over"
		}))
		if _, has := ev["seat"]; has {
			t.Fatalf("무승부 종료 이벤트에 seat 가 있다: %v", ev)
		}

		over := smPayloadMap(t, c.waitFor(t, SMMsgGameOver))
		if over["winner"] != "" || over["winnerName"] != "" || over["reason"] != "draw" {
			t.Fatalf("game_over = %v, want 무승부/draw", over)
		}
		line, ok := over["line"].([]interface{})
		if !ok || len(line) != 0 {
			t.Fatalf("무승부 line = %#v, want [] (null 금지)", over["line"])
		}
	}
}

// TestSMForfeitOnGraceExpiry 유예 시간 안에 돌아오지 않으면 남은 쪽의 몰수승
func TestSMForfeitOnGraceExpiry(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, 150*time.Millisecond)
	defer cleanup()

	clients, sessions, states := startSMGame(t, url)
	red := smRedIdx(t, states)
	yellow := 1 - red
	defer clients[red].conn.Close()

	smMoveBoth(t, clients, red, 3)

	clients[yellow].conn.Close()
	notice := smPayloadMap(t, clients[red].waitFor(t, SMMsgOpponentDisconnected))
	if notice["message"] == "" {
		t.Fatalf("끊김 알림에 message 가 없다: %v", notice)
	}
	if _, ok := notice["graceSeconds"]; !ok {
		t.Fatalf("끊김 알림에 graceSeconds 가 없다: %v", notice)
	}

	over := smPayloadMap(t, clients[red].waitFor(t, SMMsgGameOver))
	if over["winner"] != string(SMRed) || over["reason"] != "forfeit" {
		t.Fatalf("game_over = %v, want red/forfeit", over)
	}
	if over["winnerName"] != states[red]["redName"] {
		t.Fatalf("winnerName = %v, want %v", over["winnerName"], states[red]["redName"])
	}
	line, ok := over["line"].([]interface{})
	if !ok || len(line) != 0 {
		t.Fatalf("몰수 line = %#v, want [] (null 금지)", over["line"])
	}
	clients[red].waitFor(t, SMMsgSessionExpired)

	// 만료된 세션으로는 돌아올 수 없다
	late := smDial(t, url)
	defer late.conn.Close()
	late.send(t, SMMessage{Type: SMMsgRejoinGame, Payload: SMRejoinGamePayload{SessionID: sessions[yellow]}})
	late.waitFor(t, SMMsgSessionExpired)
}

// smPlayVsBotToEnd 봇전에서 사람 자리도 같은 brain 으로 두어 game_over 까지 진행한다
func smPlayVsBotToEnd(t *testing.T, c *smTestClient, seed int64) map[string]interface{} {
	t.Helper()
	brain := newSMBrain(rand.New(rand.NewSource(seed)))
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		msg := c.waitMatch(t, "봇전 진행", func(SMMessage) bool { return true })
		if msg.Type == SMMsgGameOver {
			return smPayloadMap(t, msg)
		}
		if msg.Type == SMMsgError {
			t.Fatalf("봇전 중 오류: %v", msg.Payload)
		}
		if reply := brain.decide(msg); reply != nil {
			c.send(t, *reply)
		}
	}
	t.Fatal("사목 봇전이 30초 안에 끝나지 않았다")
	return nil
}

// TestSMVsBotCompletes 봇전 완주. 사람이 빨강(선공)이고 봇은 불법 수 없이 끝까지 둔다.
func TestSMVsBotCompletes(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	c := smDial(t, url)
	defer c.conn.Close()
	c.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "사람", VsBot: true}})
	joined := smPayloadMap(t, c.waitFor(t, SMMsgPlayerJoined))
	if joined["yourColor"] != string(SMRed) {
		t.Fatalf("봇전 사람 색 = %v, want red(선공)", joined["yourColor"])
	}
	if joined["sessionId"] == "" || joined["gameId"] == "" {
		t.Fatalf("입장 확인에 sessionId·gameId 가 없다: %v", joined)
	}

	over := smPlayVsBotToEnd(t, c, 42)
	switch over["reason"] {
	case "four":
		if line := over["line"].([]interface{}); len(line) < SMConnect {
			t.Fatalf("승리인데 이어진 줄이 %d개: %v", len(line), line)
		}
	case "draw":
		if over["winner"] != "" {
			t.Fatalf("무승부인데 winner = %v", over["winner"])
		}
	default:
		t.Fatalf("봇전 종료 사유 = %v, want four 또는 draw", over["reason"])
	}
}

// TestSMVsBotRematchAndExpiry 봇전 재대결은 신청 즉시 다시 시작하고,
// 재대결 창이 지나면 세션이 만료되어 같은 연결로 새로 입장할 수 있다.
func TestSMVsBotRematchAndExpiry(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	c := smDial(t, url)
	defer c.conn.Close()
	c.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "사람", VsBot: true}})
	c.waitFor(t, SMMsgPlayerJoined)
	smPlayVsBotToEnd(t, c, 7)

	// 재대결: 봇은 바로 수락한다. 사람은 다시 빨강.
	c.send(t, SMMessage{Type: SMMsgRematch})
	joined := smPayloadMap(t, c.waitFor(t, SMMsgPlayerJoined))
	if joined["yourColor"] != string(SMRed) {
		t.Fatalf("봇전 재대결 사람 색 = %v, want red", joined["yourColor"])
	}
	state := smPayloadMap(t, c.waitFor(t, SMMsgGameState))
	if state["moveCount"].(float64) != 0 || state["currentColor"] != string(SMRed) {
		t.Fatalf("재대결 스냅샷 이상: moveCount=%v current=%v", state["moveCount"], state["currentColor"])
	}
	if state["yellowName"] != botName {
		t.Fatalf("재대결 노랑 이름 = %v, want %s", state["yellowName"], botName)
	}

	// 둘째 판을 끝내고 재대결을 신청하지 않으면 창이 지나 세션이 만료된다
	brain := newSMBrain(rand.New(rand.NewSource(8)))
	if reply := brain.decide(SMMessage{Type: SMMsgGameState, Payload: state}); reply != nil {
		c.send(t, *reply)
	}
	smPlayVsBotToEnd(t, c, 8)
	c.waitFor(t, SMMsgSessionExpired)

	// 같은 연결로 새 게임에 입장할 수 있다 (연타 가드에 걸리지 않는다)
	c.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "사람", VsBot: true}})
	again := smPayloadMap(t, c.waitFor(t, SMMsgPlayerJoined))
	if again["sessionId"] == "" || again["sessionId"] == joined["sessionId"] {
		t.Fatalf("새 입장의 sessionId = %v (이전 %v), want 새 값", again["sessionId"], joined["sessionId"])
	}
}

// TestSMWaitingAndLeave 혼자 기다리다 나가면 대기 방이 정리되어 다음 두 사람이 서로 만난다
func TestSMWaitingAndLeave(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	loner := smDial(t, url)
	loner.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "먼저"}})
	loner.waitFor(t, SMMsgPlayerJoined)
	waiting := smPayloadMap(t, loner.waitFor(t, SMMsgWaitingPlayer))
	if waiting["message"] == "" {
		t.Fatalf("대기 알림에 message 가 없다: %v", waiting)
	}

	// 같은 연결의 두 번째 입장은 무시된다 (연타 가드): 혼자서는 게임이 시작되지 않는다
	loner.send(t, SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "먼저"}})
	loner.conn.Close()
	time.Sleep(100 * time.Millisecond)

	clients, _, states := startSMGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	for i, state := range states {
		if state["redName"] != "A" || state["yellowName"] != "B" {
			t.Fatalf("클라 %d: 나간 사람과 매칭됐다: %v / %v", i, state["redName"], state["yellowName"])
		}
	}
}
