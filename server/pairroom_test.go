package server

import (
	"strings"
	"testing"
	"time"
)

// 2인 게임의 사설 방 규칙을 모든 2인 허브에 대해 확인한다.
//   - 한 게임에 사설 방 여러 개와 공용 대기가 서로 섞이지 않고 함께 열린다
//   - 두 명이 찬 방의 코드로는 들어갈 수 없고, 거절당한 연결은 다른 방에 들어갈 수 있다
//   - 방을 만든 사람이 끊겼다 돌아와도 같은 코드로 친구와 만난다
//   - 판이 끝난 방의 코드는 바로 다시 쓸 수 있고, 상대가 떠나 몰수된 방의 코드도 풀린다
//   - 코드 형식이 아닌 값은 세션을 만들기 전에 거절한다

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
	forEachPairHubWithGrace(t, defaultDisconnectGrace, run)
}

func forEachPairHubWithGrace(t *testing.T, grace time.Duration, run func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope])) {
	t.Helper()
	for _, hub := range rejoinHubs {
		if !hub.twoPlayer {
			continue
		}
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServerWithGrace(t, hub, grace)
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

// TestPairRoomCodeReleasedAfterForfeit 상대가 돌아오지 않아 끝난 방의 코드로 새 방이 열린다.
// 코드를 돌려놓지 않으면 서버를 다시 띄울 때까지 "이미 두 명이 들어간 방" 으로 잠긴다.
func TestPairRoomCodeReleasedAfterForfeit(t *testing.T) {
	forEachPairHubWithGrace(t, 100*time.Millisecond, func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope]) {
		host, friend := dial(), dial()
		oldGame, code := pairJoin(t, host, hub, "방장", "NEW")
		pairJoin(t, friend, hub, "친구", code)
		pairStarted(t, host, hub, "방장")
		friend.conn.Close()

		// 유예가 끝나기 전에는 찬 방이라 거절당한다. 같은 연결로 풀릴 때까지 다시 시도한다
		next := dial()
		var newGame string
		for deadline := time.Now().Add(5 * time.Second); newGame == ""; {
			if time.Now().After(deadline) {
				t.Fatal("몰수로 끝난 방의 코드가 풀리지 않았다")
			}
			next.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "다음", "room": code}})
			m := next.waitMatch(t, "입장 결과", func(m rawEnvelope) bool {
				return strings.HasSuffix(m.Type, "player_joined") || strings.HasSuffix(m.Type, "error")
			})
			if strings.HasSuffix(m.Type, "player_joined") {
				newGame = asPayloadMap(t, m.Payload)["gameId"].(string)
			} else {
				time.Sleep(20 * time.Millisecond)
			}
		}
		if newGame == oldGame {
			t.Fatal("몰수로 끝난 방에 들어갔다")
		}
		if g, c := pairJoin(t, dial(), hub, "다음 친구", code); g != newGame || c != code {
			t.Fatalf("새 방에서 만나지 못했다: game=%s code=%s", g, c)
		}
	})
}

// TestRoomCodeFormatOnEveryHub 다인 게임도 같은 규칙으로 거절하고, 그 연결은 그대로 입장할 수 있다
func TestRoomCodeFormatOnEveryHub(t *testing.T) {
	for _, hub := range rejoinHubs {
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServer(t, hub)
			defer cleanup()
			c := dialWS[rawEnvelope](t, url)
			defer c.conn.Close()
			for _, bad := range []string{"AB", "AB234", "방 이름", strings.Repeat("A", 1000)} {
				c.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "손님", "room": bad}})
				m := c.waitMatch(t, "형식 오류 거절", func(m rawEnvelope) bool {
					p, _ := m.Payload.(map[string]interface{})
					return strings.HasSuffix(m.Type, "error") || p["sessionId"] != nil
				})
				if got := asPayloadMap(t, m.Payload)["message"]; got != roomCodeInvalidMsg {
					t.Fatalf("room=%.10q 응답 = %s %v", bad, m.Type, got)
				}
			}
			c.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "손님", "room": "ab23"}})
			joined := c.waitMatch(t, "올바른 코드로 입장", func(m rawEnvelope) bool {
				p, _ := m.Payload.(map[string]interface{})
				return p["sessionId"] != nil
			})
			if code := asPayloadMap(t, joined.Payload)["roomCode"]; code != nil && code != "AB23" {
				t.Fatalf("roomCode = %v", code)
			}
		})
	}
}

// TestPairRoomRejectsMalformedCode 코드 형식이 아닌 값은 거절하고, 그 연결은 그대로 다시 입장할 수 있다
func TestPairRoomRejectsMalformedCode(t *testing.T) {
	forEachPairHub(t, func(t *testing.T, hub rejoinHub, dial func() *testConn[rawEnvelope]) {
		c := dial()
		for _, bad := range []string{"AB", "AB234", "AB10", "방 이름", strings.Repeat("A", 1000)} {
			c.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": "손님", "room": bad}})
			m := c.waitMatch(t, "형식 오류 거절", func(m rawEnvelope) bool {
				return strings.HasSuffix(m.Type, "player_joined") || strings.HasSuffix(m.Type, "error")
			})
			if got := asPayloadMap(t, m.Payload)["message"]; got != roomCodeInvalidMsg {
				t.Fatalf("room=%.10q 응답 = %s %v", bad, m.Type, got)
			}
		}
		if _, code := pairJoin(t, c, hub, "손님", " ab23 "); code != "AB23" {
			t.Fatalf("올바른 코드로 들어가지 못했다: %q", code)
		}
	})
}

// TestPairRoomBotIgnoresCode 혼자 연습은 방을 쓰지 않으므로 덜 채운 코드가 실려 와도 시작한다
func TestPairRoomBotIgnoresCode(t *testing.T) {
	_, url, cleanup := newOMTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	c := dialWS[rawEnvelope](t, url)
	defer c.conn.Close()
	c.send(t, rawEnvelope{Type: string(OMMsgJoinGame), Payload: map[string]interface{}{"name": "나", "room": "AB", "vsBot": true}})
	c.waitMatch(t, "봇전 시작", func(m rawEnvelope) bool { return m.Type == string(OMMsgGameState) })
}

// TestPairRoomCodeReusableAfterGameOver 판이 끝난 뒤 "다시 하기"로 같은 코드에 들어오면 새 방이 열리고,
// 끝난 방이 나중에 치워져도 새 방의 코드는 살아 있다.
func TestPairRoomCodeReusableAfterGameOver(t *testing.T) {
	hub, dial, black, _, oldGame, code := finishedOmokRoom(t)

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

// TestPairRoomRematchKeepsCode 재대결로 다시 시작해도 입장 확인에 방 코드가 실린다
func TestPairRoomRematchKeepsCode(t *testing.T) {
	_, _, black, white, game, code := finishedOmokRoom(t)
	black.send(t, rawEnvelope{Type: string(OMMsgRematch)})
	white.send(t, rawEnvelope{Type: string(OMMsgRematch)})
	for _, c := range []*testConn[rawEnvelope]{black, white} {
		p := asPayloadMap(t, c.waitMatch(t, "재대결 입장 확인", func(m rawEnvelope) bool {
			return m.Type == string(OMMsgPlayerJoined)
		}).Payload)
		if p["gameId"] != game || p["roomCode"] != code {
			t.Fatalf("재대결 입장 확인 = game %v code %v, want %s %s", p["gameId"], p["roomCode"], game, code)
		}
	}
}

// finishedOmokRoom 사설 방에서 오목 한 판을 흑 승리로 끝낸 상태를 만든다 (재대결 창이 열려 있다)
func finishedOmokRoom(t *testing.T) (hub rejoinHub, dial func() *testConn[rawEnvelope], black, white *testConn[rawEnvelope], gameID, code string) {
	t.Helper()
	_, url, cleanup := newOMTestServer(t, defaultDisconnectGrace)
	t.Cleanup(cleanup)
	hub = rejoinHub{joinType: string(OMMsgJoinGame), rejoin: string(OMMsgRejoinGame), stateType: string(OMMsgGameState)}
	dial = func() *testConn[rawEnvelope] {
		c := dialWS[rawEnvelope](t, url)
		t.Cleanup(func() { c.conn.Close() })
		return &c
	}

	black, white = dial(), dial()
	gameID, code = pairJoin(t, black, hub, "흑", "NEW")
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
	return hub, dial, black, white, gameID, code
}

// TestPairRoomSTModeFollowsKnownMode 방장이 끊긴 사이 친구가 코드만으로 방을 먼저 열어도
// 모드를 아는 사람의 모드로 시작한다. 이미 정해진 모드는 나중에 온 사람이 바꾸지 못한다.
func TestPairRoomSTModeFollowsKnownMode(t *testing.T) {
	_, url, cleanup := newSTTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	for i, tc := range []struct {
		first, second string
		tactic        bool
	}{
		{"", "tactic", true},
		{"", "basic", false},
		{"", "", false},
		{"tactic", "", true},
		{"tactic", "basic", true},
		{"basic", "tactic", false},
	} {
		code := "ST2" + string(roomCodeAlphabet[i])
		clients := []*stTestClient{stDial(t, url), stDial(t, url)}
		for j, mode := range []string{tc.first, tc.second} {
			clients[j].send(t, STMessage{Type: STMsgJoinGame,
				Payload: STJoinGamePayload{PlayerName: string(rune('A' + j)), Mode: mode, Room: code}})
			clients[j].waitFor(t, STMsgPlayerJoined)
		}
		for _, c := range clients {
			state := stPayloadMap(t, c.waitFor(t, STMsgGameState))
			if state["tacticMode"] != tc.tactic {
				t.Fatalf("%q 다음 %q: tacticMode = %v, want %v", tc.first, tc.second, state["tacticMode"], tc.tactic)
			}
			c.conn.Close()
		}
	}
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
