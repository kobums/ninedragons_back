package server

import (
	"strings"
	"testing"
)

// 2인 게임의 사설 방 규칙을 모든 2인 허브에 대해 확인한다.
//   - 한 게임에 사설 방 여러 개와 공용 대기가 서로 섞이지 않고 함께 열린다
//   - 두 명이 찬 방의 코드로는 들어갈 수 없고, 거절당한 연결은 다른 방에 들어갈 수 있다
//   - 방을 만든 사람이 끊겼다 돌아와도 같은 코드로 친구와 만난다
//   - 판이 끝난 방의 코드는 바로 다시 쓸 수 있다

// pairJoin 방 코드로 입장하고 입장 확인(gameId·roomCode 포함)을 돌려준다
func pairJoin(t *testing.T, c *testConn[rawEnvelope], hub rejoinHub, name, room string) (gameID, code string) {
	t.Helper()
	c.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": name, "room": room}})
	msg := c.waitMatch(t, name+" 입장 확인", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "player_joined") })
	p := asPayloadMap(t, msg.Payload)
	return p["gameId"].(string), p["roomCode"].(string)
}

// pairStarted 판이 시작되면 시작 알림이나 첫 스냅샷이 온다 (게임마다 둘 중 하나가 먼저다)
func pairStarted(t *testing.T, c *testConn[rawEnvelope], hub rejoinHub, name string) {
	t.Helper()
	c.waitMatch(t, name+" 시작 알림", func(m rawEnvelope) bool {
		return m.Type == hub.stateType || strings.HasSuffix(m.Type, "game_start")
	})
}

func forEachPairHub(t *testing.T, run func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope])) {
	t.Helper()
	for _, hub := range rejoinHubs {
		if !hub.twoPlayer {
			continue
		}
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServer(t, hub)
			t.Cleanup(cleanup)
			run(t, hub, func() *testConn[rawEnvelope] {
				c := dialWS[rawEnvelope](t, url)
				t.Cleanup(func() { c.conn.Close() })
				return &c
			})
		})
	}
}

func TestPairRoomsAreIsolated(t *testing.T) {
	forEachPairHub(t, func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope]) {
		host1, host2, public := dial(), dial(), dial()
		game1, code1 := pairJoin(t, host1, hub, "방장1", "NEW")
		game2, code2 := pairJoin(t, host2, hub, "방장2", "NEW")
		gameP, codeP := pairJoin(t, public, hub, "공용1", "")

		if len(code1) != roomCodeLen || len(code2) != roomCodeLen || code1 == code2 {
			t.Fatalf("발급 코드가 잘못됐다: %q, %q", code1, code2)
		}
		if codeP != "" {
			t.Fatalf("공용 매칭에 방 코드가 붙었다: %q", codeP)
		}
		if game1 == game2 || game1 == gameP || game2 == gameP {
			t.Fatalf("방이 섞였다: %s, %s, %s", game1, game2, gameP)
		}

		// 소문자로 넣어도 같은 방이다
		friend1 := dial()
		if g, c := pairJoin(t, friend1, hub, "친구1", strings.ToLower(code1)); g != game1 || c != code1 {
			t.Fatalf("친구가 다른 방에 들어갔다: game=%s code=%s", g, c)
		}
		pairStarted(t, host1, hub, "방장1")
		pairStarted(t, friend1, hub, "친구1")

		// 찬 방은 거절하고, 거절당한 연결은 그대로 다른 방에 들어갈 수 있다
		friend2 := dial()
		friend2.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "친구2", "room": code1}})
		full := friend2.waitMatch(t, "찬 방 거절", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "error") })
		if got := asPayloadMap(t, full.Payload)["message"]; got != roomFullMsg {
			t.Fatalf("거절 문구 = %v", got)
		}
		if g, _ := pairJoin(t, friend2, hub, "친구2", code2); g != game2 {
			t.Fatalf("친구2 가 다른 방에 들어갔다: %s", g)
		}
		pairStarted(t, host2, hub, "방장2")

		// 그동안 공용 대기는 그대로다
		public2 := dial()
		if g, _ := pairJoin(t, public2, hub, "공용2", ""); g != gameP {
			t.Fatalf("공용 매칭이 끊겼다: %s, want %s", g, gameP)
		}
		pairStarted(t, public, hub, "공용1")
	})
}

// TestPairRoomHostReturns 초대 링크를 보내러 나갔다가 연결이 끊긴 방장이 돌아오는 경우.
// 그사이 친구가 먼저 들어와 있어도 같은 코드로 만난다.
func TestPairRoomHostReturns(t *testing.T) {
	forEachPairHub(t, func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope]) {
		host := dial()
		host.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "방장", "room": "NEW"}})
		joined := asPayloadMap(t, host.waitMatch(t, "방장 입장 확인", func(m rawEnvelope) bool {
			return strings.HasSuffix(m.Type, "player_joined")
		}).Payload)
		oldGame, code, session := joined["gameId"].(string), joined["roomCode"].(string), joined["sessionId"].(string)
		host.conn.Close()

		// 서버가 끊김을 처리해 방을 치울 때까지 기다린다
		back := dial()
		rawRejoin(t, back, hub, session)
		back.waitMatch(t, "세션 만료 응답", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "session_expired") })

		friend := dial()
		game, _ := pairJoin(t, friend, hub, "친구", code)
		if game == oldGame {
			t.Fatal("주인 없는 옛 방에 들어갔다")
		}
		if g, c := pairJoin(t, back, hub, "방장", code); g != game || c != code {
			t.Fatalf("돌아온 방장이 다른 방에 들어갔다: game=%s code=%s", g, c)
		}
		pairStarted(t, friend, hub, "친구")
		pairStarted(t, back, hub, "방장")
	})
}

// TestPairRoomCodeReusableAfterGameOver 판이 끝난 뒤 "다시 하기"로 같은 코드에 들어오면 새 방이 열리고,
// 끝난 방이 나중에 치워져도 새 방의 코드는 살아 있다.
func TestPairRoomCodeReusableAfterGameOver(t *testing.T) {
	_, url, cleanup := newOMTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	hub := rejoinHub{joinType: string(OMMsgJoinGame), rejoin: string(OMMsgRejoinGame), stateType: string(OMMsgGameState)}
	dial := func() *testConn[rawEnvelope] {
		c := dialWS[rawEnvelope](t, url)
		t.Cleanup(func() { c.conn.Close() })
		return &c
	}

	black, white := dial(), dial()
	oldGame, code := pairJoin(t, black, hub, "흑", "NEW")
	pairJoin(t, white, hub, "백", code)
	isState := func(m rawEnvelope) bool { return m.Type == string(OMMsgGameState) }
	black.waitMatch(t, "첫 스냅샷", isState)
	white.waitMatch(t, "첫 스냅샷", isState)
	move := func(c *testConn[rawEnvelope], row, col int) {
		c.send(t, rawEnvelope{Type: string(OMMsgMove), Payload: map[string]interface{}{"row": row, "col": col}})
		black.waitMatch(t, "흑 스냅샷", isState)
		white.waitMatch(t, "백 스냅샷", isState)
	}
	for i := 0; i < 4; i++ {
		move(black, 7, 3+i)
		move(white, 0, 2*i)
	}
	move(black, 7, 7)
	black.waitMatch(t, "종료 알림", func(m rawEnvelope) bool { return m.Type == string(OMMsgGameOver) })

	again := dial()
	newGame, newCode := pairJoin(t, again, hub, "흑", code)
	if newGame == oldGame || newCode != code {
		t.Fatalf("같은 코드로 새 방이 열리지 않았다: game=%s code=%s", newGame, newCode)
	}

	// 끝난 방이 재대결 창 만료로 치워진 뒤에도 새 방에 들어갈 수 있다
	black.waitMatch(t, "옛 방 정리", func(m rawEnvelope) bool { return m.Type == string(OMMsgSessionExpired) })
	friend := dial()
	if g, _ := pairJoin(t, friend, hub, "백", code); g != newGame {
		t.Fatalf("끝난 방을 치우면서 새 방의 코드까지 사라졌다: %s, want %s", g, newGame)
	}
	pairStarted(t, again, hub, "흑")
}

// TestPairRoomHiddenFromLobby 사설 방은 게임 선택 화면의 대기 표시에 나오지 않는다
func TestPairRoomHiddenFromLobby(t *testing.T) {
	h := NewRVHub()
	lobbySetWaiting("reversi", false)
	room := h.roomForJoin("AB23")
	if lobbyWaitingFor("reversi") {
		t.Fatal("사설 방이 공용 대기로 표시됐다")
	}
	public := h.roomForJoin("")
	if !lobbyWaitingFor("reversi") {
		t.Fatal("공용 대기가 표시되지 않았다")
	}
	h.closeRoom(room)
	if !lobbyWaitingFor("reversi") {
		t.Fatal("사설 방을 닫았는데 공용 대기 표시가 꺼졌다")
	}
	h.closeRoom(public)
	if lobbyWaitingFor("reversi") || len(h.rooms) != 0 || len(h.privateRooms) != 0 {
		t.Fatal("닫은 방이 남아 있다")
	}
}
