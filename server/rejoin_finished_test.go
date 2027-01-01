package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ndRejoinFinished 끝난 판에 재접속해 결과와 재대결 창의 상태를 받는다
func ndRejoinFinished(t *testing.T, url, sessionID string) (*testClient, map[string]interface{}) {
	t.Helper()
	c := dial(t, url)
	t.Cleanup(func() { c.conn.Close() })
	c.send(t, Message{Type: MsgRejoinGame, Payload: RejoinGamePayload{SessionID: sessionID}})
	if state := payloadMap(t, c.waitFor(t, MsgGameState)); state["isOver"] != true {
		t.Fatalf("끝난 판의 스냅샷 isOver = %v, want true", state["isOver"])
	}
	status := payloadMap(t, c.waitFor(t, MsgRematchStatus))
	if left := status["secondsLeft"].(float64); left != 1 { // 테스트의 재대결 창은 0.7초
		t.Fatalf("secondsLeft = %v, want 1", left)
	}
	if over := payloadMap(t, c.waitFor(t, MsgGameOver)); over["winner"] != string(Blue) || over["blueWins"] != float64(5) {
		t.Fatalf("다시 받은 결과가 다르다: %v", over)
	}
	return c, status
}

// TestRejoinFinishedGameAcceptsRematch 판이 끝난 뒤 끊겼다 돌아온 사람이 상대의 신청을 보고 수락한다
func TestRejoinFinishedGameAcceptsRematch(t *testing.T) {
	_, url, cleanup := newTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	c1, c2, _, session2 := joinTwoPlayers(t, url)
	defer c1.conn.Close()
	ndPlayHumansToGameOver(t, c1, c2)

	c1.send(t, Message{Type: MsgRematch})
	c2.waitFor(t, MsgRematchOffer)
	c2.conn.Close()
	c1.waitFor(t, MsgOpponentDisconnected)

	back, status := ndRejoinFinished(t, url, session2)
	c1.waitFor(t, MsgOpponentReconnected)
	if status["opponentRequested"] != true || status["youRequested"] != false {
		t.Fatalf("재대결 상태 = %v, want 상대만 신청", status)
	}
	back.send(t, Message{Type: MsgRematch})
	c1.waitFor(t, MsgGameStart)
	back.waitFor(t, MsgGameStart)
}

// TestGraceDoesNotCloseRematchWindow 판이 끝나기 직전에 끊긴 사람의 유예가 먼저 끝나도
// 재대결 창은 닫히지 않는다
func TestGraceDoesNotCloseRematchWindow(t *testing.T) {
	_, url, cleanup := newTestServer(t, 200*time.Millisecond)
	defer cleanup()
	c1, c2, session1, _ := joinTwoPlayers(t, url)
	defer c2.conn.Close()
	ndPlayHumansUntilLastTile(t, c1, c2)

	c1.conn.Close()
	c2.waitFor(t, MsgOpponentDisconnected)
	c2.send(t, Message{Type: MsgPlayTile, Payload: PlayTilePayload{Tile: 5}})
	c2.waitFor(t, MsgGameOver)

	time.Sleep(350 * time.Millisecond) // 유예(0.2초)는 지나고 창(0.7초)은 열려 있다
	back, _ := ndRejoinFinished(t, url, session1)
	back.send(t, Message{Type: MsgRematch})
	c2.waitFor(t, MsgRematchOffer)
}

// TestRejectedRematchIsForgotten 상대가 없어 거절된 신청은 남지 않는다.
// 돌아온 상대가 신청하면 바로 시작하지 않고 다시 묻는다.
func TestRejectedRematchIsForgotten(t *testing.T) {
	_, url, cleanup := newTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	c1, c2, _, session2 := joinTwoPlayers(t, url)
	defer c1.conn.Close()
	ndPlayHumansToGameOver(t, c1, c2)

	c2.conn.Close()
	c1.waitFor(t, MsgOpponentDisconnected)
	c1.send(t, Message{Type: MsgRematch})
	c1.waitFor(t, MsgError)

	back, status := ndRejoinFinished(t, url, session2)
	if status["opponentRequested"] != false || status["youRequested"] != false {
		t.Fatalf("재대결 상태 = %v, want 신청 없음", status)
	}
	back.send(t, Message{Type: MsgRematch})
	got := c1.waitMatch(t, "재대결 제안", func(m Message) bool { return m.Type == MsgRematchOffer || m.Type == MsgGameStart })
	if got.Type != MsgRematchOffer {
		t.Fatal("거절됐던 신청으로 새 판이 시작됐다")
	}
}

// TestNCRejoinFinishedGame 넘버체인지도 끝난 판으로 돌아오면 결과를 다시 받는다
func TestNCRejoinFinishedGame(t *testing.T) {
	_, url, cleanup := newNCTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	c := ncDial(t, url)
	c.send(t, NCMessage{Type: NCMsgJoinGame, Payload: NCJoinGamePayload{PlayerName: "사람", VsBot: true}})
	sessionID := ncPayloadMap(t, c.waitFor(t, NCMsgPlayerJoined))["sessionId"].(string)
	ncPlayVsBotToGameOver(t, c)
	c.conn.Close()

	back := ncDial(t, url)
	defer back.conn.Close()
	back.send(t, NCMessage{Type: NCMsgRejoinGame, Payload: NCRejoinGamePayload{SessionID: sessionID}})
	if state := ncPayloadMap(t, back.waitFor(t, NCMsgGameState)); state["isOver"] != true {
		t.Fatalf("끝난 판의 스냅샷 isOver = %v, want true", state["isOver"])
	}
	back.waitFor(t, NCMsgRematchStatus)
	if over := ncPayloadMap(t, back.waitFor(t, NCMsgGameOver)); over["reason"] == "" {
		t.Fatalf("종료 사유가 비었다: %v", over)
	}
	back.send(t, NCMessage{Type: NCMsgRematch})
	back.waitFor(t, NCMsgGameStart)
}

// TestPairSnapshotsCarryPhase 화면은 스냅샷의 phase 로 끝난 판과 새 판을 구분한다.
// 구룡투와 넘버체인지는 재접속 때만 스냅샷을 보내고 isOver 로 알린다 (위 테스트).
func TestPairSnapshotsCarryPhase(t *testing.T) {
	forEachPairHub(t, func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope]) {
		a, b := dial(), dial()
		_, code := pairJoin(t, a, hub, "가", "NEW")
		pairJoin(t, b, hub, "나", code)
		if hub.stateType == string(MsgGameState) || hub.stateType == string(NCMsgGameState) {
			return
		}
		first := a.waitMatch(t, "첫 스냅샷", func(m rawEnvelope) bool { return m.Type == hub.stateType })
		if phase, _ := asPayloadMap(t, first.Payload)["phase"].(string); phase == "" || phase == "game_over" {
			t.Fatalf("첫 스냅샷의 phase = %q", phase)
		}
	})
}

// TestNBSnapshotReportsGameOver 숫자 야구는 스냅샷의 phase 를 따로 만들어서 직접 확인한다
func TestNBSnapshotReportsGameOver(t *testing.T) {
	game := NewNBGame("g")
	for _, want := range []NBPhase{NBPhaseSetup, NBPhasePlay, NBPhaseGameOver} {
		game.Phase = want
		if got := buildNBState(game, NBFirst, true).Phase; got != want {
			t.Errorf("스냅샷의 phase = %s, want %s", got, want)
		}
	}
}

// TestEveryRejoinRestoresResult 2인 허브가 모두 끝난 판으로 돌아온 사람에게 재대결 창의 상태와
// 결과를 보내는지 소스로 본다. 새 2인 게임이 빠뜨리면 실패한다.
func TestEveryRejoinRestoresResult(t *testing.T) {
	files, _ := filepath.Glob("*hub.go")
	checked := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), ") handleRematch(") {
			continue
		}
		_, body, _ := strings.Cut(string(src), ") handleRejoin(")
		body, _, _ = strings.Cut(body, "\n}\n")
		status, over := strings.Index(body, "MsgRematchStatus"), strings.Index(body, "MsgGameOver,")
		if status < 0 || over < status {
			t.Errorf("%s: 끝난 판으로 돌아온 사람에게 결과를 보내지 않는다", f)
		}
		checked++
	}
	if checked < 14 {
		t.Fatalf("2인 허브를 %d개만 찾았다", checked)
	}
}
