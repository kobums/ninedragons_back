package server

import (
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestOversizedMessageClosesConnection 상한을 넘는 메시지는 처리하지 않고 그 연결만 끊는다.
// 상한 안의 메시지는 그대로 받는다. 읽기 경로는 모든 게임이 readLoop 하나를 함께 쓴다.
func TestOversizedMessageClosesConnection(t *testing.T) {
	_, url, cleanup := newOMTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	dial := func() *websocket.Conn {
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
	join := func(size int) []byte {
		head, tail := `{"type":"om_join_game","payload":{"name":"`, `"}}`
		return []byte(head + strings.Repeat("a", size-len(head)-len(tail)) + tail)
	}

	big, normal := dial(), dial()
	if err := big.WriteMessage(websocket.TextMessage, join(maxMessageSize+1)); err != nil {
		t.Fatal(err)
	}
	if _, data, err := big.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseMessageTooBig) {
		t.Fatalf("큰 메시지에 연결이 끊기지 않았다: %.80s, %v", data, err)
	}

	if err := normal.WriteMessage(websocket.TextMessage, join(maxMessageSize)); err != nil {
		t.Fatal(err)
	}
	if _, data, err := normal.ReadMessage(); err != nil || !strings.Contains(string(data), "om_player_joined") {
		t.Fatalf("상한 안의 메시지를 받지 않았다: %.80s, %v", data, err)
	}
}

// TestNCUnknownTeamFallsBack 없는 팀 이름으로 들어오면 빈 팀에 배정한다.
// 예전에는 그 이름이 자리로 잡혀, 블록을 낼 수 없는 판이 시작됐다.
func TestNCUnknownTeamFallsBack(t *testing.T) {
	g := NewNCGame("g")
	if got := g.AddPlayer("가", "foo"); got != Team1 {
		t.Fatalf("첫 사람 팀 = %q", got)
	}
	if got := g.AddPlayer("나", "foo"); got != Team2 {
		t.Fatalf("둘째 사람 팀 = %q", got)
	}
	if !g.IsReady() {
		t.Fatal("두 팀이 찼는데 시작할 수 없다")
	}
	if got := NewNCGame("g2").AddPlayer("다", Team2); got != Team2 {
		t.Fatalf("고른 팀이 무시됐다: %q", got)
	}
}
