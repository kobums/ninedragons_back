package server

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// nbSeenMessage 테스트 클라이언트가 받은 메시지 한 건 (타입과 JSON 원문)
type nbSeenMessage struct {
	Type NBMessageType
	Raw  string
}

// nbTestClient 공용 testConn 에 게임 메시지 타입의 waitFor 를 얹은 래퍼.
// 건너뛴 것까지 받은 메시지를 전부 적어 두어 비밀 숫자 누출을 통째로 검사한다.
type nbTestClient struct {
	testConn[NBMessage]
	seen []nbSeenMessage
}

func newNBTestServer(t *testing.T, grace time.Duration) (*NBHub, string, func()) {
	t.Helper()
	hub := NewNBHub()
	hub.grace = grace
	go hub.Run()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeNBWs(hub, w, r)
	}))
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	return hub, wsURL, ts.Close
}

func nbDial(t *testing.T, url string) *nbTestClient {
	t.Helper()
	return &nbTestClient{testConn: dialWS[NBMessage](t, url)}
}

// waitWhere 조건에 맞는 메시지가 올 때까지 읽는다. 지나친 메시지도 모두 seen 에 남긴다.
func (c *nbTestClient) waitWhere(t *testing.T, name string, match func(NBMessage) bool) NBMessage {
	t.Helper()
	return c.waitMatch(t, name, func(m NBMessage) bool {
		raw, _ := json.Marshal(m)
		c.seen = append(c.seen, nbSeenMessage{Type: m.Type, Raw: string(raw)})
		return match(m)
	})
}

// waitFor 지정한 타입의 메시지가 올 때까지 읽는다 (다른 타입은 건너뜀)
func (c *nbTestClient) waitFor(t *testing.T, msgType NBMessageType) NBMessage {
	t.Helper()
	return c.waitWhere(t, string(msgType), func(m NBMessage) bool { return m.Type == msgType })
}

// assertNoSecret 지금까지 받은 모든 메시지의 JSON 원문에 secret 이 없는지 확인한다.
// 무작위 ID(gameId·sessionId)에 우연히 같은 숫자열이 들어갈 수 있어 그 부분은 빼고 본다.
func (c *nbTestClient) assertNoSecret(t *testing.T, who, secret string, ids ...string) {
	t.Helper()
	if len(c.seen) == 0 {
		t.Fatalf("%s: 검사할 메시지가 없다", who)
	}
	for _, m := range c.seen {
		raw := m.Raw
		for _, id := range ids {
			raw = strings.ReplaceAll(raw, id, "")
		}
		if strings.Contains(raw, secret) {
			t.Fatalf("%s 가 받은 %s 에 상대의 비밀 숫자 %s 가 실렸다: %s", who, m.Type, secret, m.Raw)
		}
	}
}

func nbPayloadMap(t *testing.T, msg NBMessage) map[string]interface{} {
	t.Helper()
	return asPayloadMap(t, msg.Payload)
}

func (c *nbTestClient) setSecret(t *testing.T, secret string) {
	t.Helper()
	c.send(t, NBMessage{Type: NBMsgSetSecret, Payload: NBSetSecretPayload{Secret: secret}})
}

func (c *nbTestClient) guess(t *testing.T, guess string) {
	t.Helper()
	c.send(t, NBMessage{Type: NBMsgGuess, Payload: NBGuessPayload{Guess: guess}})
}

// nbTestGame 2인 입장 직후(setup)의 테스트 판. first·second 는 자리 기준이다.
type nbTestGame struct {
	first, second               *nbTestClient
	firstSession, secondSession string
	gameID                      string
	firstState, secondState     map[string]interface{}
}

// ids 누출 검사에서 빼고 볼 무작위 ID 들
func (g *nbTestGame) ids() []string {
	return []string{g.gameID, g.firstSession, g.secondSession}
}

func (g *nbTestGame) close() {
	g.first.conn.Close()
	g.second.conn.Close()
}

// startNBGame 2인 입장 → setup 진입. 먼저 들어간 쪽이 first 다.
func startNBGame(t *testing.T, url string) *nbTestGame {
	t.Helper()
	g := &nbTestGame{first: nbDial(t, url), second: nbDial(t, url)}
	nbJoinPair(t, g)
	return g
}

// nbJoinPair 두 연결을 차례로 입장시켜 setup 스냅샷까지 받는다
func nbJoinPair(t *testing.T, g *nbTestGame) {
	t.Helper()
	g.first.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "보리"}})
	joined := nbPayloadMap(t, g.first.waitFor(t, NBMsgPlayerJoined))
	if joined["yourSide"] != string(NBFirst) {
		t.Fatalf("먼저 입장한 쪽의 자리 = %v, want first", joined["yourSide"])
	}
	g.firstSession = joined["sessionId"].(string)
	g.gameID = joined["gameId"].(string)
	g.first.waitFor(t, NBMsgWaitingPlayer)

	g.second.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "콩이"}})
	joined = nbPayloadMap(t, g.second.waitFor(t, NBMsgPlayerJoined))
	if joined["yourSide"] != string(NBSecond) {
		t.Fatalf("나중에 입장한 쪽의 자리 = %v, want second", joined["yourSide"])
	}
	g.secondSession = joined["sessionId"].(string)

	g.firstState = nbPayloadMap(t, g.first.waitFor(t, NBMsgGameState))
	g.secondState = nbPayloadMap(t, g.second.waitFor(t, NBMsgGameState))
}

// bothStates 두 사람이 다음 스냅샷을 받을 때까지 기다린다 (순서 보장용)
func (g *nbTestGame) bothStates(t *testing.T) (map[string]interface{}, map[string]interface{}) {
	t.Helper()
	return nbPayloadMap(t, g.first.waitFor(t, NBMsgGameState)), nbPayloadMap(t, g.second.waitFor(t, NBMsgGameState))
}

// setSecrets 두 사람이 비밀 숫자를 정해 play 로 들어간다. play 진입 스냅샷을 돌려준다.
func (g *nbTestGame) setSecrets(t *testing.T, firstSecret, secondSecret string) (map[string]interface{}, map[string]interface{}) {
	t.Helper()
	g.first.setSecret(t, firstSecret)
	g.bothStates(t)
	g.second.setSecret(t, secondSecret)
	return g.bothStates(t)
}

// nbGuessList 스냅샷의 기록을 "숫자:스트라이크:볼" 문자열 목록으로 편다
func nbGuessList(t *testing.T, state map[string]interface{}, key string) []string {
	t.Helper()
	raw, ok := state[key].([]interface{})
	if !ok {
		t.Fatalf("%s 가 배열이 아니다: %#v", key, state[key])
	}
	out := []string{}
	for _, item := range raw {
		m := item.(map[string]interface{})
		out = append(out, fmt.Sprintf("%s:%v:%v", m["guess"], m["strike"], m["ball"]))
	}
	return out
}

func nbSameList(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

// TestNBSetupSnapshot 시작 스냅샷: setup 단계, 비밀 숫자 키 없음, 빈 기록은 배열
func TestNBSetupSnapshot(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.close()

	for who, state := range map[string]map[string]interface{}{"first": g.firstState, "second": g.secondState} {
		if state["yourSide"] != who {
			t.Fatalf("%s: yourSide = %v", who, state["yourSide"])
		}
		if state["phase"] != "setup" || state["currentSide"] != "first" {
			t.Fatalf("%s: phase=%v currentSide=%v, want setup/first", who, state["phase"], state["currentSide"])
		}
		if state["firstName"] != "보리" || state["secondName"] != "콩이" {
			t.Fatalf("%s: 이름 = %v / %v", who, state["firstName"], state["secondName"])
		}
		if state["digits"].(float64) != 3 || state["maxRounds"].(float64) != 12 || state["round"].(float64) != 1 {
			t.Fatalf("%s: digits=%v maxRounds=%v round=%v", who, state["digits"], state["maxRounds"], state["round"])
		}
		if _, ok := state["yourSecret"]; ok {
			t.Fatalf("%s: 아직 안 정했는데 yourSecret 키가 있다: %v", who, state["yourSecret"])
		}
		for _, key := range []string{"youReady", "opponentReady", "youSolved", "opponentSolved"} {
			if state[key] != false {
				t.Fatalf("%s: %s = %v, want false", who, key, state[key])
			}
		}
		if state["opponentConnected"] != true {
			t.Fatalf("%s: opponentConnected = %v", who, state["opponentConnected"])
		}
		if len(nbGuessList(t, state, "yourGuesses")) != 0 || len(nbGuessList(t, state, "opponentGuesses")) != 0 {
			t.Fatalf("%s: 시작 기록이 비어 있지 않다", who)
		}
	}
}

// TestNBSecretStaysHidden 입장부터 종료 직전까지 상대의 비밀 숫자가 어떤 메시지에도 없어야 한다.
// 같은 라운드 판정(선공이 맞혀도 후공의 추리까지 받은 뒤 종료)과 종료 시 공개도 함께 본다.
func TestNBSecretStaysHidden(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.close()
	const firstSecret, secondSecret = "905", "384"

	// first 만 정한 상태: 본인에게만 숫자가 실리고 상대는 준비 여부만 안다
	g.first.setSecret(t, firstSecret)
	ev := nbPayloadMap(t, g.second.waitFor(t, NBMsgEvent))
	if ev["kind"] != "secret_set" || ev["seat"] != "first" || ev["name"] != "보리" {
		t.Fatalf("이벤트 = %v, want secret_set/first/보리", ev)
	}
	if ev["message"] != "보리님이 비밀 숫자를 정했습니다" {
		t.Fatalf("secret_set 문구 = %v", ev["message"])
	}
	fs, ss := g.bothStates(t)
	if fs["yourSecret"] != firstSecret || fs["youReady"] != true || fs["opponentReady"] != false || fs["phase"] != "setup" {
		t.Fatalf("first 스냅샷 이상: %v", fs)
	}
	if _, ok := ss["yourSecret"]; ok || ss["youReady"] != false || ss["opponentReady"] != true || ss["phase"] != "setup" {
		t.Fatalf("second 스냅샷 이상: %v", ss)
	}

	// 한 번 정한 숫자는 못 바꾼다
	g.first.setSecret(t, "906")
	g.first.waitFor(t, NBMsgError)

	g.second.setSecret(t, secondSecret)
	fs, ss = g.bothStates(t)
	if fs["phase"] != "play" || ss["phase"] != "play" || fs["currentSide"] != "first" {
		t.Fatalf("play 진입 실패: %v / %v", fs, ss)
	}
	if fs["yourSecret"] != firstSecret || ss["yourSecret"] != secondSecret {
		t.Fatalf("내 비밀 숫자 = %v / %v", fs["yourSecret"], ss["yourSecret"])
	}

	// 차례가 아닌 추리와 형식이 틀린 추리는 거부
	g.second.guess(t, "123")
	g.second.waitFor(t, NBMsgError)
	g.first.guess(t, "122")
	g.first.waitFor(t, NBMsgError)

	// 1라운드
	g.first.guess(t, "348") // 384 에 1스트라이크 2볼
	ev = nbPayloadMap(t, g.second.waitFor(t, NBMsgEvent))
	if ev["kind"] != "guessed" || ev["seat"] != "first" ||
		ev["message"] != "보리님이 348을 추리했습니다. 1스트라이크 2볼" {
		t.Fatalf("guessed 이벤트 = %v", ev)
	}
	fs, ss = g.bothStates(t)
	if !nbSameList(nbGuessList(t, fs, "yourGuesses"), []string{"348:1:2"}) ||
		!nbSameList(nbGuessList(t, ss, "opponentGuesses"), []string{"348:1:2"}) {
		t.Fatalf("추리 기록 이상: %v / %v", fs["yourGuesses"], ss["opponentGuesses"])
	}
	if fs["currentSide"] != "second" || fs["round"].(float64) != 1 {
		t.Fatalf("first 추리 뒤 currentSide=%v round=%v", fs["currentSide"], fs["round"])
	}

	g.second.guess(t, "126") // 905 에 아웃
	ev = nbPayloadMap(t, g.first.waitFor(t, NBMsgEvent))
	if ev["message"] != "콩이님이 126을 추리했습니다. 아웃" {
		t.Fatalf("guessed 문구 = %v", ev["message"])
	}
	fs, _ = g.bothStates(t)
	if fs["currentSide"] != "first" || fs["round"].(float64) != 2 {
		t.Fatalf("라운드 넘김 실패: currentSide=%v round=%v", fs["currentSide"], fs["round"])
	}

	// 이미 했던 추리는 거부
	g.first.guess(t, "348")
	g.first.waitFor(t, NBMsgError)

	// 2라운드: 후공은 한 자리만 다른 추리까지 간다
	g.first.guess(t, "381")
	g.bothStates(t)
	g.second.guess(t, "915") // 905 에 2스트라이크
	g.bothStates(t)

	// 여기까지 받은 모든 메시지에 상대의 비밀 숫자가 없어야 한다
	g.first.assertNoSecret(t, "first", secondSecret, g.ids()...)
	g.second.assertNoSecret(t, "second", firstSecret, g.ids()...)

	// 3라운드: 선공이 맞힌다. 후공의 추리가 남았으므로 아직 끝나지 않는다.
	g.first.guess(t, secondSecret)
	ev = nbPayloadMap(t, g.second.waitFor(t, NBMsgEvent))
	if ev["message"] != "보리님이 384를 추리했습니다. 정답" {
		t.Fatalf("정답 문구 = %v", ev["message"])
	}
	fs, ss = g.bothStates(t)
	if fs["youSolved"] != true || fs["opponentSolved"] != false || ss["youSolved"] != false || ss["opponentSolved"] != true {
		t.Fatalf("solved 표시 이상: %v / %v", fs, ss)
	}
	if fs["phase"] != "play" || fs["currentSide"] != "second" || fs["round"].(float64) != 3 {
		t.Fatalf("선공 정답 뒤 phase=%v currentSide=%v round=%v, want play/second/3",
			fs["phase"], fs["currentSide"], fs["round"])
	}

	// 선공이 한 번 더 보내 허브를 한 바퀴 돌린다. 그때까지 종료 통보가 없어야 한다.
	g.first.guess(t, "125")
	g.first.waitFor(t, NBMsgError)
	for _, m := range g.first.seen {
		if m.Type == NBMsgGameOver {
			t.Fatal("후공의 추리를 받기 전에 게임이 끝났다")
		}
	}
	// 선공이 맞힌 뒤에도 후공에게는 선공의 숫자가 가지 않는다
	g.second.assertNoSecret(t, "second", firstSecret, g.ids()...)

	// 후공이 못 맞히면 선공 승리, 두 비밀 숫자 공개
	g.second.guess(t, "954")
	for who, c := range map[string]*nbTestClient{"first": g.first, "second": g.second} {
		over := nbPayloadMap(t, c.waitFor(t, NBMsgGameOver))
		if over["winner"] != "first" || over["winnerName"] != "보리" || over["reason"] != "solved" {
			t.Fatalf("%s: game_over = %v, want first/보리/solved", who, over)
		}
		if over["firstSecret"] != firstSecret || over["secondSecret"] != secondSecret {
			t.Fatalf("%s: 공개된 비밀 숫자 = %v / %v", who, over["firstSecret"], over["secondSecret"])
		}
		if over["rounds"].(float64) != 3 {
			t.Fatalf("%s: rounds = %v, want 3", who, over["rounds"])
		}
	}
}

// TestNBRejoinRestores 재접속하면 내 비밀 숫자와 두 기록이 그대로 돌아온다
func TestNBRejoinRestores(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.first.conn.Close()
	const firstSecret, secondSecret = "905", "384"
	g.setSecrets(t, firstSecret, secondSecret)

	g.first.guess(t, "348")
	g.bothStates(t)
	g.second.guess(t, "950")
	g.bothStates(t)
	g.first.guess(t, "123")
	g.bothStates(t)

	// 후공이 끊고 재접속
	g.second.conn.Close()
	g.first.waitFor(t, NBMsgOpponentDisconnected)

	rejoined := nbDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: g.secondSession}})
	g.first.waitFor(t, NBMsgOpponentReconnected)

	state := nbPayloadMap(t, rejoined.waitFor(t, NBMsgGameState))
	if state["yourSide"] != "second" || state["yourSecret"] != secondSecret {
		t.Fatalf("복원 yourSide=%v yourSecret=%v", state["yourSide"], state["yourSecret"])
	}
	if state["phase"] != "play" || state["currentSide"] != "second" || state["round"].(float64) != 2 {
		t.Fatalf("복원 phase=%v currentSide=%v round=%v, want play/second/2",
			state["phase"], state["currentSide"], state["round"])
	}
	if state["youReady"] != true || state["opponentReady"] != true || state["opponentConnected"] != true {
		t.Fatalf("복원 준비·연결 표시 이상: %v", state)
	}
	if got := nbGuessList(t, state, "yourGuesses"); !nbSameList(got, []string{"950:1:2"}) {
		t.Fatalf("복원된 내 추리 = %v, want [950:1:2]", got)
	}
	if got := nbGuessList(t, state, "opponentGuesses"); !nbSameList(got, []string{"348:1:2", "123:0:1"}) {
		t.Fatalf("복원된 상대 추리 = %v, want [348:1:2 123:0:1]", got)
	}
	rejoined.assertNoSecret(t, "재접속한 second", firstSecret, g.ids()...)

	// 이어서 둘 수 있다
	rejoined.guess(t, "126")
	state = nbPayloadMap(t, rejoined.waitFor(t, NBMsgGameState))
	if len(nbGuessList(t, state, "yourGuesses")) != 2 || state["round"].(float64) != 3 {
		t.Fatalf("재접속 뒤 추리가 반영되지 않음: %v", state)
	}
}

// TestNBRejoinInSetup setup 단계에서 재접속해도 정해 둔 비밀 숫자가 돌아온다
func TestNBRejoinInSetup(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.second.conn.Close()
	g.first.setSecret(t, "905")
	g.bothStates(t)

	g.first.conn.Close()
	g.second.waitFor(t, NBMsgOpponentDisconnected)

	rejoined := nbDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: g.firstSession}})
	state := nbPayloadMap(t, rejoined.waitFor(t, NBMsgGameState))
	if state["phase"] != "setup" || state["yourSecret"] != "905" || state["youReady"] != true || state["opponentReady"] != false {
		t.Fatalf("setup 복원 이상: %v", state)
	}
}

// TestNBDrawAndRematch 같은 라운드에 둘 다 맞히면 무승부, 재대결하면 비밀 숫자와 기록이 비워진다
func TestNBDrawAndRematch(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.close()
	g.setSecrets(t, "905", "384")

	g.first.guess(t, "123")
	g.bothStates(t)
	g.second.guess(t, "126")
	g.bothStates(t)
	g.first.guess(t, "384")
	g.bothStates(t)
	g.second.guess(t, "905")

	clients := []*nbTestClient{g.first, g.second}
	for _, c := range clients {
		over := nbPayloadMap(t, c.waitFor(t, NBMsgGameOver))
		if over["winner"] != "" || over["winnerName"] != "" || over["reason"] != "both_solved" {
			t.Fatalf("game_over = %v, want 무승부/both_solved", over)
		}
		if over["firstSecret"] != "905" || over["secondSecret"] != "384" || over["rounds"].(float64) != 2 {
			t.Fatalf("game_over 공개 정보 이상: %v", over)
		}
	}

	// 재대결: first 신청 → second 에게 offer, second 신청 → 같은 방에서 재시작
	g.first.send(t, NBMessage{Type: NBMsgRematch})
	g.second.waitFor(t, NBMsgRematchOffer)
	g.second.send(t, NBMessage{Type: NBMsgRematch})

	sides := map[string]*nbTestClient{}
	for i, c := range clients {
		joined := nbPayloadMap(t, c.waitFor(t, NBMsgPlayerJoined))
		if joined["gameId"] != g.gameID {
			t.Fatalf("재대결 gameId = %v, want %v", joined["gameId"], g.gameID)
		}
		state := nbPayloadMap(t, c.waitFor(t, NBMsgGameState))
		if state["yourSide"] != joined["yourSide"] {
			t.Fatalf("클라 %d: 입장 확인과 스냅샷의 자리가 다르다: %v / %v", i, joined["yourSide"], state["yourSide"])
		}
		sides[state["yourSide"].(string)] = c

		if state["phase"] != "setup" || state["round"].(float64) != 1 || state["currentSide"] != "first" {
			t.Fatalf("클라 %d: 재대결 phase=%v round=%v currentSide=%v", i, state["phase"], state["round"], state["currentSide"])
		}
		if _, ok := state["yourSecret"]; ok {
			t.Fatalf("클라 %d: 재대결인데 예전 비밀 숫자가 남았다: %v", i, state["yourSecret"])
		}
		for _, key := range []string{"youReady", "opponentReady", "youSolved", "opponentSolved"} {
			if state[key] != false {
				t.Fatalf("클라 %d: 재대결 %s = %v, want false", i, key, state[key])
			}
		}
		if len(nbGuessList(t, state, "yourGuesses")) != 0 || len(nbGuessList(t, state, "opponentGuesses")) != 0 {
			t.Fatalf("클라 %d: 재대결인데 예전 기록이 남았다: %v", i, state)
		}
	}
	if len(sides) != 2 {
		t.Fatalf("재대결 자리 배정 이상: %v", sides)
	}

	// 새 판에서는 지난 판에 쓴 숫자와 추리를 다시 쓸 수 있고, 후공만 맞히면 후공이 이긴다
	sides["first"].setSecret(t, "905")
	for _, c := range clients {
		c.waitFor(t, NBMsgGameState)
	}
	sides["second"].setSecret(t, "384")
	for _, c := range clients {
		c.waitFor(t, NBMsgGameState)
	}
	sides["first"].guess(t, "123")
	for _, c := range clients {
		c.waitFor(t, NBMsgGameState)
	}
	sides["second"].guess(t, "905")
	for _, c := range clients {
		over := nbPayloadMap(t, c.waitFor(t, NBMsgGameOver))
		if over["winner"] != "second" || over["reason"] != "solved" || over["rounds"].(float64) != 1 {
			t.Fatalf("재대결 game_over = %v, want second/solved/1", over)
		}
	}
}

// TestNBForfeitInSetup 한쪽이 숫자를 정하기 전에 떠나 돌아오지 않으면 몰수, 안 정한 쪽 숫자는 ""
func TestNBForfeitInSetup(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, 150*time.Millisecond)
	defer cleanup()

	g := startNBGame(t, url)
	defer g.first.conn.Close()
	g.first.setSecret(t, "905")
	g.bothStates(t)

	g.second.conn.Close()
	g.first.waitFor(t, NBMsgOpponentDisconnected)

	over := nbPayloadMap(t, g.first.waitFor(t, NBMsgGameOver))
	if over["winner"] != "first" || over["winnerName"] != "보리" || over["reason"] != "forfeit" {
		t.Fatalf("game_over = %v, want first/보리/forfeit", over)
	}
	secondSecret, ok := over["secondSecret"]
	if over["firstSecret"] != "905" || !ok || secondSecret != "" {
		t.Fatalf("몰수 공개 정보 = %v / %v, want 905 / \"\"", over["firstSecret"], secondSecret)
	}
	if over["rounds"].(float64) != 0 {
		t.Fatalf("rounds = %v, want 0", over["rounds"])
	}
	g.first.waitFor(t, NBMsgSessionExpired)
}

// TestNBVsBotCompletes 봇전 완주와 봇전 재대결. 사람 자리도 같은 brain 이 대신 둔다.
func TestNBVsBotCompletes(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	c := nbDial(t, url)
	defer c.conn.Close()
	c.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "사람", VsBot: true}})
	joined := nbPayloadMap(t, c.waitFor(t, NBMsgPlayerJoined))
	if joined["yourSide"] != string(NBFirst) {
		t.Fatalf("봇전 사람 자리 = %v, want first(선공)", joined["yourSide"])
	}

	brain := newNBBrain(rand.New(rand.NewSource(42)))
	// playOut 한 판을 끝까지 둔다. 첫 스냅샷에서 봇이 이미 숫자를 정했는지도 본다.
	playOut := func(label string) map[string]interface{} {
		sawFirstState := false
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			msg := c.waitWhere(t, "봇전 진행", func(NBMessage) bool { return true })
			if msg.Type == NBMsgGameOver {
				return nbPayloadMap(t, msg)
			}
			if msg.Type == NBMsgGameState && !sawFirstState {
				sawFirstState = true
				state := nbPayloadMap(t, msg)
				if state["phase"] != "setup" || state["opponentReady"] != true || state["youReady"] != false {
					t.Fatalf("%s 첫 스냅샷 이상 (봇은 입장 즉시 숫자를 정해야 함): %v", label, state)
				}
				if _, ok := state["yourSecret"]; ok {
					t.Fatalf("%s 첫 스냅샷에 yourSecret 키가 있다: %v", label, state)
				}
				if len(nbGuessList(t, state, "yourGuesses")) != 0 || len(nbGuessList(t, state, "opponentGuesses")) != 0 {
					t.Fatalf("%s 첫 스냅샷에 기록이 남아 있다: %v", label, state)
				}
			}
			if reply := brain.decide(msg); reply != nil {
				c.send(t, *reply)
			}
		}
		t.Fatalf("숫자 야구 %s 이 20초 안에 끝나지 않았다", label)
		return nil
	}

	over := playOut("봇전")
	if over["reason"] == "forfeit" || over["firstSecret"] == "" || over["secondSecret"] == "" {
		t.Fatalf("봇전 game_over 이상: %v", over)
	}

	// 봇전 재대결은 신청 즉시 새 판
	c.send(t, NBMessage{Type: NBMsgRematch})
	c.waitFor(t, NBMsgPlayerJoined)
	over = playOut("봇전 재대결")
	if over["reason"] == "forfeit" {
		t.Fatalf("봇전 재대결 game_over 이상: %v", over)
	}
}

// nbFinishedGame 선공이 1라운드에 맞혀 끝난 판 (재대결 창이 열린 상태)
func nbFinishedGame(t *testing.T, url string) *nbTestGame {
	t.Helper()
	g := startNBGame(t, url)
	g.setSecrets(t, "123", "456")
	g.first.guess(t, "456")
	g.bothStates(t)
	g.second.guess(t, "789")
	g.first.waitFor(t, NBMsgGameOver)
	g.second.waitFor(t, NBMsgGameOver)
	return g
}

// 이미 다른 판에 앉아 있는 연결이 보낸 재접속 요청은 무시된다.
// 받아 주면 그 연결이 두 방에 걸치고, 옛 방의 재대결이 자리를 다시 배정한 뒤에는
// 상대 자리로 행동하거나 상대의 비밀 숫자가 실린 스냅샷을 받게 된다.
func TestNBRejoinFromSeatedConnectionIgnored(t *testing.T) {
	// 재대결의 자리 배정이 map 순회 순서를 타므로 여러 번 돌려 양쪽 배정을 모두 지난다
	for attempt := 0; attempt < 8; attempt++ {
		func() {
			_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
			defer cleanup()

			// 진행 중인 판: 선공이 비밀 숫자를 정해 둔다
			g := &nbTestGame{first: nbDial(t, url), second: nbDial(t, url)}
			defer g.close()
			const victimSecret = "905"
			nbJoinPair(t, g)
			g.first.setSecret(t, victimSecret)
			g.bothStates(t)

			// 끝난 판: 재대결 창이 열려 있다
			side := nbFinishedGame(t, url)
			defer side.close()

			// 끝난 판의 연결이 진행 중인 판의 후공 세션으로 재접속을 시도한다
			side.first.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: g.secondSession}})

			// 끝난 판의 재대결이 성사될 때까지, 그 연결에는 진행 중인 판의 메시지가 오지 않는다
			side.first.send(t, NBMessage{Type: NBMsgRematch})
			side.second.waitFor(t, NBMsgRematchOffer)
			side.second.send(t, NBMessage{Type: NBMsgRematch})
			side.first.waitWhere(t, "끝난 판의 재입장 확인", func(m NBMessage) bool {
				p, _ := m.Payload.(map[string]interface{})
				if p["gameId"] == g.gameID {
					t.Fatalf("다른 판에 앉은 연결이 진행 중인 판의 %s 를 받았다", m.Type)
				}
				return m.Type == NBMsgPlayerJoined && p["gameId"] == side.gameID
			})

			// 그 연결이 비밀 숫자를 정해도 진행 중인 판에는 닿지 않는다
			side.first.setSecret(t, "321")
			side.first.waitWhere(t, "끝난 판의 새 스냅샷", func(m NBMessage) bool {
				p, _ := m.Payload.(map[string]interface{})
				if p["gameId"] == g.gameID {
					t.Fatalf("다른 판에 앉은 연결이 진행 중인 판의 %s 를 받았다", m.Type)
				}
				return m.Type == NBMsgGameState && p["youReady"] == true
			})
			ids := append(g.ids(), side.ids()...)
			side.first.assertNoSecret(t, "다른 판에 앉은 연결", victimSecret, ids...)

			// 진행 중인 판의 후공 자리는 원래 연결이 그대로 갖고 있다
			g.second.setSecret(t, "384")
			state := nbPayloadMap(t, g.second.waitWhere(t, "후공의 play 스냅샷", func(m NBMessage) bool {
				p, _ := m.Payload.(map[string]interface{})
				return m.Type == NBMsgGameState && p["youReady"] == true
			}))
			if state["yourSide"] != string(NBSecond) || state["yourSecret"] != "384" {
				t.Fatalf("후공 스냅샷 = side %v secret %v, want second 384", state["yourSide"], state["yourSecret"])
			}
			firstState := nbPayloadMap(t, g.first.waitWhere(t, "선공의 play 스냅샷", func(m NBMessage) bool {
				p, _ := m.Payload.(map[string]interface{})
				return m.Type == NBMsgGameState && p["opponentReady"] == true
			}))
			if firstState["yourSecret"] != victimSecret {
				t.Fatalf("선공의 비밀 숫자가 바뀌었다: %v", firstState["yourSecret"])
			}

			// 후공 세션으로 새 연결이 재접속하면 후공 자리의 스냅샷만 받는다
			rejoined := nbDial(t, url)
			defer rejoined.conn.Close()
			rejoined.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: g.secondSession}})
			state = nbPayloadMap(t, rejoined.waitFor(t, NBMsgGameState))
			if state["yourSide"] != string(NBSecond) || state["yourSecret"] != "384" {
				t.Fatalf("재접속 스냅샷 = side %v secret %v, want second 384", state["yourSide"], state["yourSecret"])
			}
			rejoined.assertNoSecret(t, "재접속한 후공", victimSecret, ids...)
		}()
	}
}

// 상대를 기다리던 사람의 세션으로 새 연결이 재접속하면 대기방을 통째로 정리한다.
// 세션만 지우면 주인 없는 대기방이 남아 다음 입장자가 빈자리와 짝지어진다.
func TestNBRejoinWhileWaitingClosesRoom(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	waiting := nbDial(t, url)
	defer waiting.conn.Close()
	waiting.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "보리"}})
	joined := nbPayloadMap(t, waiting.waitFor(t, NBMsgPlayerJoined))
	oldGame := joined["gameId"]
	waiting.waitFor(t, NBMsgWaitingPlayer)

	// 망이 바뀌어 새 연결이 같은 세션으로 돌아온 상황
	back := nbDial(t, url)
	defer back.conn.Close()
	back.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: joined["sessionId"].(string)}})
	back.waitFor(t, NBMsgSessionExpired)

	// 다시 입장하면 새 대기방의 선공이 된다
	back.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "보리"}})
	joined = nbPayloadMap(t, back.waitFor(t, NBMsgPlayerJoined))
	if joined["yourSide"] != string(NBFirst) || joined["gameId"] == oldGame {
		t.Fatalf("다시 입장한 결과 = side %v, 옛 방 재사용 %v", joined["yourSide"], joined["gameId"] == oldGame)
	}
	back.waitFor(t, NBMsgWaitingPlayer)

	// 다음 입장자는 살아 있는 상대와 짝지어진다
	next := nbDial(t, url)
	defer next.conn.Close()
	next.send(t, NBMessage{Type: NBMsgJoinGame, Payload: NBJoinGamePayload{PlayerName: "콩이"}})
	state := nbPayloadMap(t, next.waitFor(t, NBMsgGameState))
	if state["yourSide"] != string(NBSecond) || state["opponentConnected"] != true || state["gameId"] != joined["gameId"] {
		t.Fatalf("다음 입장자 스냅샷 = side %v, 상대 접속 %v", state["yourSide"], state["opponentConnected"])
	}
}

// 끊긴 사이에 판이 끝난 사람이 재접속하면 스냅샷에 이어 결과도 다시 받는다
func TestNBRejoinAfterGameOverResendsResult(t *testing.T) {
	_, url, cleanup := newNBTestServer(t, defaultDisconnectGrace)
	defer cleanup()

	g := nbFinishedGame(t, url)
	defer g.first.conn.Close()
	g.second.conn.Close()

	rejoined := nbDial(t, url)
	defer rejoined.conn.Close()
	rejoined.send(t, NBMessage{Type: NBMsgRejoinGame, Payload: NBRejoinGamePayload{SessionID: g.secondSession}})
	rejoined.waitFor(t, NBMsgGameState)
	over := nbPayloadMap(t, rejoined.waitFor(t, NBMsgGameOver))
	if over["winner"] != string(NBFirst) || over["firstSecret"] != "123" || over["secondSecret"] != "456" {
		t.Fatalf("다시 받은 결과 = %v", over)
	}
}

// 자리를 넘겨준 옛 연결은 같은 방·같은 자리 값을 갖고 있어도 행동할 수 없다
func TestNBRoomOfRequiresSeatOwner(t *testing.T) {
	h := NewNBHub()
	game := NewNBGame("g")
	game.AddPlayer("가")
	game.AddPlayer("나")
	if err := game.Start(); err != nil {
		t.Fatal(err)
	}
	room := &nbRoom{Game: game, Clients: map[NBSide]*NBClient{}}
	h.rooms[game.ID] = room

	owner := &NBClient{Hub: h}
	owner.GameID, owner.Side = game.ID, NBFirst
	room.Clients[NBFirst] = owner
	stale := &NBClient{Hub: h}
	stale.GameID, stale.Side = game.ID, NBFirst

	if h.roomOf(owner) != room {
		t.Fatal("자리 주인이 자기 방을 찾지 못했다")
	}
	if h.roomOf(stale) != nil {
		t.Fatal("자리 주인이 아닌 연결이 방을 찾았다")
	}
}
