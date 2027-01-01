package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRematchAfterOpponentLeft 재대결을 신청하고 떠난 사람과는 다시 시작하지 않는다.
// 예전에는 남은 사람이 신청하는 순간 빈자리를 상대로 새 판이 열렸다.
func TestRematchAfterOpponentLeft(t *testing.T) {
	_, _, black, white, _, _ := finishedOmokRoom(t)
	black.send(t, rawEnvelope{Type: string(OMMsgRematch)})
	white.waitMatch(t, "재대결 제안", func(m rawEnvelope) bool { return m.Type == string(OMMsgRematchOffer) })
	black.conn.Close()
	white.waitMatch(t, "상대 끊김", func(m rawEnvelope) bool { return m.Type == string(OMMsgOpponentDisconnected) })

	white.send(t, rawEnvelope{Type: string(OMMsgRematch)})
	m := white.waitMatch(t, "재대결 응답", func(m rawEnvelope) bool {
		return m.Type == string(OMMsgError) || m.Type == string(OMMsgPlayerJoined) || m.Type == string(OMMsgGameState)
	})
	if m.Type != string(OMMsgError) || asPayloadMap(t, m.Payload)["message"] != opponentLeftMsg {
		t.Fatalf("떠난 상대와 재대결이 시작됐다: %s %v", m.Type, m.Payload)
	}
}

// TestEveryRematchChecksOpponent 2인 허브의 재대결 처리가 모두 상대의 접속을 먼저 확인하는지
// 소스로 본다. 새 2인 게임이 이 확인을 빠뜨리면 실패한다.
func TestEveryRematchChecksOpponent(t *testing.T) {
	files, _ := filepath.Glob("*hub.go")
	checked := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		_, body, found := strings.Cut(string(src), ") handleRematch(")
		if !found {
			continue
		}
		body, _, _ = strings.Cut(body, "\n}\n")
		connected, left, restart := strings.Index(body, "!opponent.Connected"), strings.Index(body, "opponentLeftMsg"), strings.Index(body, "restartRematch(room)")
		if connected < 0 || left < connected || restart < left {
			t.Errorf("%s: 재대결을 시작하기 전에 상대가 있는지 확인하지 않는다", f)
		}
		if strings.Index(body, "room.Rematch[client.") < left {
			t.Errorf("%s: 거절한 신청이 기록에 남는다", f)
		}
		checked++
	}
	if checked < 14 {
		t.Fatalf("재대결 처리를 %d개만 찾았다", checked)
	}
}
