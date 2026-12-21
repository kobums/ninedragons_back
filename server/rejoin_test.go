package server

import (
	"encoding/json"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 재접속 처리의 공통 규칙을 모든 허브에 대해 확인한다.
//   - 이미 자리에 앉은 연결이 보낸 재접속 요청은 무시한다 (다른 세션을 이어받지 못한다)
//   - 상대를 기다리던 세션으로 재접속이 오면 대기방을 통째로 정리한다 (2인 게임)
//   - 끊긴 사이에 판이 끝났으면 스냅샷에 이어 결과를 다시 보낸다 (2인 게임)

// rawEnvelope 게임에 상관없이 쓰는 봉투
type rawEnvelope struct {
	Type    string      `json:"type"`
	Payload interface{} `json:"payload,omitempty"`
}

type rejoinHub struct {
	name      string
	handler   func(grace time.Duration) http.HandlerFunc
	joinType  string
	rejoin    string
	stateType string
	// 둘이 모이면 바로 시작하는 2인 게임 (대기방 정리 대상)
	twoPlayer bool
}

var rejoinHubs = []rejoinHub{
	{"av", func(grace time.Duration) http.HandlerFunc {
		h := NewAVHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeAVWs(h, w, r) }
	}, string(AVMsgJoinGame), string(AVMsgRejoin), string(AVMsgGameState), false},
	{"az", func(grace time.Duration) http.HandlerFunc {
		h := NewAZHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeAZWs(h, w, r) }
	}, string(AZMsgJoinGame), string(AZMsgRejoin), string(AZMsgGameState), false},
	{"bg", func(grace time.Duration) http.HandlerFunc {
		h := NewBGHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeBGWs(h, w, r) }
	}, string(BGMsgJoinGame), string(BGMsgRejoin), string(BGMsgGameState), false},
	{"bz", func(grace time.Duration) http.HandlerFunc {
		h := NewBZHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeBZWs(h, w, r) }
	}, string(BZMsgJoinGame), string(BZMsgRejoin), string(BZMsgGameState), false},
	{"cc", func(grace time.Duration) http.HandlerFunc {
		h := NewCCHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCCWs(h, w, r) }
	}, string(CCMsgJoinGame), string(CCMsgRejoin), string(CCMsgGameState), false},
	{"ck", func(grace time.Duration) http.HandlerFunc {
		h := NewCKHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCKWs(h, w, r) }
	}, string(CKMsgJoinGame), string(CKMsgRejoinGame), string(CKMsgGameState), true},
	{"cn", func(grace time.Duration) http.HandlerFunc {
		h := NewCNHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCNWs(h, w, r) }
	}, string(CNMsgJoinGame), string(CNMsgRejoin), string(CNMsgGameState), false},
	{"cp", func(grace time.Duration) http.HandlerFunc {
		h := NewCPHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCPWs(h, w, r) }
	}, string(CPMsgJoinGame), string(CPMsgRejoin), string(CPMsgGameState), false},
	{"cr", func(grace time.Duration) http.HandlerFunc {
		h := NewCRHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCRWs(h, w, r) }
	}, string(CRMsgJoinGame), string(CRMsgRejoin), string(CRMsgGameState), false},
	{"cs", func(grace time.Duration) http.HandlerFunc {
		h := NewCSHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCSWs(h, w, r) }
	}, string(CSMsgJoinGame), string(CSMsgRejoinGame), string(CSMsgGameState), true},
	{"ct", func(grace time.Duration) http.HandlerFunc {
		h := NewCTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCTWs(h, w, r) }
	}, string(CTMsgJoinGame), string(CTMsgRejoin), string(CTMsgGameState), false},
	{"cw", func(grace time.Duration) http.HandlerFunc {
		h := NewCWHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeCWWs(h, w, r) }
	}, string(CWMsgJoinGame), string(CWMsgRejoin), string(CWMsgGameState), false},
	{"dm", func(grace time.Duration) http.HandlerFunc {
		h := NewDMHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeDMWs(h, w, r) }
	}, string(DMMsgJoinGame), string(DMMsgRejoin), string(DMMsgGameState), false},
	{"dv", func(grace time.Duration) http.HandlerFunc {
		h := NewDVHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeDVWs(h, w, r) }
	}, string(DVMsgJoinLobby), string(DVMsgRejoinGame), string(DVMsgLobbyState), false},
	{"ek", func(grace time.Duration) http.HandlerFunc {
		h := NewEKHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeEKWs(h, w, r) }
	}, string(EKMsgJoinGame), string(EKMsgRejoin), string(EKMsgGameState), false},
	{"gs", func(grace time.Duration) http.HandlerFunc {
		h := NewGSHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeGSWs(h, w, r) }
	}, string(GSMsgJoinGame), string(GSMsgRejoinGame), string(GSMsgGameState), true},
	{"nd", func(grace time.Duration) http.HandlerFunc {
		h := NewHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeWs(h, w, r) }
	}, string(MsgJoinGame), string(MsgRejoinGame), string(MsgGameState), true},
	{"id", func(grace time.Duration) http.HandlerFunc {
		h := NewIDHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeIDWs(h, w, r) }
	}, string(IDMsgJoinGame), string(IDMsgRejoin), string(IDMsgGameState), false},
	{"ip", func(grace time.Duration) http.HandlerFunc {
		h := NewIPHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeIPWs(h, w, r) }
	}, string(IPMsgJoinGame), string(IPMsgRejoin), string(IPMsgGameState), false},
	{"jh", func(grace time.Duration) http.HandlerFunc {
		h := NewJHHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeJHWs(h, w, r) }
	}, string(JHMsgJoinGame), string(JHMsgRejoinGame), string(JHMsgGameState), true},
	{"jo", func(grace time.Duration) http.HandlerFunc {
		h := NewJOHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeJOWs(h, w, r) }
	}, string(JOMsgJoinGame), string(JOMsgRejoin), string(JOMsgGameState), false},
	{"kg", func(grace time.Duration) http.HandlerFunc {
		h := NewKGHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeKGWs(h, w, r) }
	}, string(KGMsgJoinGame), string(KGMsgRejoin), string(KGMsgGameState), false},
	{"kr", func(grace time.Duration) http.HandlerFunc {
		h := NewKRHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeKRWs(h, w, r) }
	}, string(KRMsgJoinGame), string(KRMsgRejoin), string(KRMsgGameState), false},
	{"lc", func(grace time.Duration) http.HandlerFunc {
		h := NewLCHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeLCWs(h, w, r) }
	}, string(LCMsgJoinGame), string(LCMsgRejoinGame), string(LCMsgGameState), true},
	{"lv", func(grace time.Duration) http.HandlerFunc {
		h := NewLVHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeLVWs(h, w, r) }
	}, string(LVMsgJoinGame), string(LVMsgRejoin), string(LVMsgGameState), false},
	{"mi", func(grace time.Duration) http.HandlerFunc {
		h := NewMIHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeMIWs(h, w, r) }
	}, string(MIMsgJoinGame), string(MIMsgRejoin), string(MIMsgGameState), false},
	{"mt", func(grace time.Duration) http.HandlerFunc {
		h := NewMTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeMTWs(h, w, r) }
	}, string(MTMsgJoinGame), string(MTMsgRejoin), string(MTMsgGameState), false},
	{"nc", func(grace time.Duration) http.HandlerFunc {
		h := NewNCHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeNCWs(h, w, r) }
	}, string(NCMsgJoinGame), string(NCMsgRejoinGame), string(NCMsgGameState), true},
	{"nm", func(grace time.Duration) http.HandlerFunc {
		h := NewNMHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeNMWs(h, w, r) }
	}, string(NMMsgJoinGame), string(NMMsgRejoin), string(NMMsgGameState), false},
	{"nt", func(grace time.Duration) http.HandlerFunc {
		h := NewNTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeNTWs(h, w, r) }
	}, string(NTMsgJoinGame), string(NTMsgRejoin), string(NTMsgGameState), false},
	{"oc", func(grace time.Duration) http.HandlerFunc {
		h := NewOCHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeOCWs(h, w, r) }
	}, string(OCMsgJoinGame), string(OCMsgRejoin), string(OCMsgGameState), false},
	{"om", func(grace time.Duration) http.HandlerFunc {
		h := NewOMHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeOMWs(h, w, r) }
	}, string(OMMsgJoinGame), string(OMMsgRejoinGame), string(OMMsgGameState), true},
	{"ot", func(grace time.Duration) http.HandlerFunc {
		h := NewOTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeOTWs(h, w, r) }
	}, string(OTMsgJoinGame), string(OTMsgRejoinGame), string(OTMsgGameState), true},
	{"qd", func(grace time.Duration) http.HandlerFunc {
		h := NewQDHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeQDWs(h, w, r) }
	}, string(QDMsgJoinGame), string(QDMsgRejoinGame), string(QDMsgGameState), true},
	{"rf", func(grace time.Duration) http.HandlerFunc {
		h := NewRFHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeRFWs(h, w, r) }
	}, string(RFMsgJoinGame), string(RFMsgRejoin), string(RFMsgGameState), false},
	{"rr", func(grace time.Duration) http.HandlerFunc {
		h := NewRRHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeRRWs(h, w, r) }
	}, string(RRMsgJoinGame), string(RRMsgRejoin), string(RRMsgGameState), false},
	{"ru", func(grace time.Duration) http.HandlerFunc {
		h := NewRUHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeRUWs(h, w, r) }
	}, string(RUMsgJoinGame), string(RUMsgRejoin), string(RUMsgGameState), false},
	{"rv", func(grace time.Duration) http.HandlerFunc {
		h := NewRVHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeRVWs(h, w, r) }
	}, string(RVMsgJoinGame), string(RVMsgRejoinGame), string(RVMsgGameState), true},
	{"sb", func(grace time.Duration) http.HandlerFunc {
		h := NewSBHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSBWs(h, w, r) }
	}, string(SBMsgJoinGame), string(SBMsgRejoin), string(SBMsgGameState), false},
	{"se", func(grace time.Duration) http.HandlerFunc {
		h := NewSEHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSEWs(h, w, r) }
	}, string(SEMsgJoinGame), string(SEMsgRejoin), string(SEMsgGameState), false},
	{"sf", func(grace time.Duration) http.HandlerFunc {
		h := NewSFHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSFWs(h, w, r) }
	}, string(SFMsgJoinGame), string(SFMsgRejoin), string(SFMsgGameState), false},
	{"sk", func(grace time.Duration) http.HandlerFunc {
		h := NewSKHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSKWs(h, w, r) }
	}, string(SKMsgJoinGame), string(SKMsgRejoin), string(SKMsgGameState), false},
	{"sl", func(grace time.Duration) http.HandlerFunc {
		h := NewSLHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSLWs(h, w, r) }
	}, string(SLMsgJoinGame), string(SLMsgRejoin), string(SLMsgGameState), false},
	{"sm", func(grace time.Duration) http.HandlerFunc {
		h := NewSMHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSMWs(h, w, r) }
	}, string(SMMsgJoinGame), string(SMMsgRejoinGame), string(SMMsgGameState), true},
	{"sp", func(grace time.Duration) http.HandlerFunc {
		h := NewSPHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSPWs(h, w, r) }
	}, string(SPMsgJoinGame), string(SPMsgRejoin), string(SPMsgGameState), false},
	{"st", func(grace time.Duration) http.HandlerFunc {
		h := NewSTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSTWs(h, w, r) }
	}, string(STMsgJoinGame), string(STMsgRejoinGame), string(STMsgGameState), true},
	{"su", func(grace time.Duration) http.HandlerFunc {
		h := NewSUHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeSUWs(h, w, r) }
	}, string(SUMsgJoinGame), string(SUMsgRejoin), string(SUMsgGameState), false},
	{"tc", func(grace time.Duration) http.HandlerFunc {
		h := NewTCHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeTCWs(h, w, r) }
	}, string(TCMsgJoinGame), string(TCMsgRejoin), string(TCMsgGameState), false},
	{"vg", func(grace time.Duration) http.HandlerFunc {
		h := NewVGHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeVGWs(h, w, r) }
	}, string(VGMsgJoinGame), string(VGMsgRejoin), string(VGMsgGameState), false},
	{"yt", func(grace time.Duration) http.HandlerFunc {
		h := NewYTHub()
		h.grace = grace
		go h.Run()
		return func(w http.ResponseWriter, r *http.Request) { ServeYTWs(h, w, r) }
	}, string(YTMsgJoinGame), string(YTMsgRejoin), string(YTMsgGameState), false},
}

func rawServer(t *testing.T, hub rejoinHub) (string, func()) {
	t.Helper()
	return rawServerWithGrace(t, hub, defaultDisconnectGrace)
}

func rawServerWithGrace(t *testing.T, hub rejoinHub, grace time.Duration) (string, func()) {
	t.Helper()
	ts := httptest.NewServer(hub.handler(grace))
	return "ws" + strings.TrimPrefix(ts.URL, "http"), ts.Close
}

func rawJoin(t *testing.T, c *testConn[rawEnvelope], hub rejoinHub, name string) string {
	t.Helper()
	c.send(t, rawEnvelope{Type: hub.joinType, Payload: map[string]interface{}{"name": name, "playerName": name}})
	msg := c.waitMatch(t, "세션이 실린 입장 확인", func(m rawEnvelope) bool {
		p, _ := m.Payload.(map[string]interface{})
		s, _ := p["sessionId"].(string)
		return s != ""
	})
	return msg.Payload.(map[string]interface{})["sessionId"].(string)
}

func rawRejoin(t *testing.T, c *testConn[rawEnvelope], hub rejoinHub, session string) {
	t.Helper()
	c.send(t, rawEnvelope{Type: hub.rejoin, Payload: map[string]interface{}{"sessionId": session}})
}

// TestRejoinFromSeatedConnectionIgnored 이미 앉은 연결이 다른 사람의 세션으로 재접속을 보내도
// 그 사람의 자리와 연결은 그대로다. 받아 주면 한 연결이 두 자리에 걸친다.
func TestRejoinFromSeatedConnectionIgnored(t *testing.T) {
	for _, hub := range rejoinHubs {
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServer(t, hub)
			defer cleanup()

			a := dialWS[rawEnvelope](t, url)
			defer a.conn.Close()
			rawJoin(t, &a, hub, "가")
			b := dialWS[rawEnvelope](t, url)
			defer b.conn.Close()
			sessionB := rawJoin(t, &b, hub, "나")

			rawRejoin(t, &a, hub, sessionB)

			// 허브가 위 요청을 처리했을 시점까지 기다린다: 뒤에 온 요청의 답이 왔으면 앞의 것도 끝났다
			probe := dialWS[rawEnvelope](t, url)
			defer probe.conn.Close()
			rawRejoin(t, &probe, hub, "없는-세션")
			probe.waitMatch(t, "세션 만료 응답", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "session_expired") })

			// b 의 연결은 끊기지 않았다 (자리를 빼앗겼다면 서버가 닫는다)
			b.conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			for {
				if _, _, err := b.conn.ReadMessage(); err != nil {
					var netErr net.Error
					if errors.As(err, &netErr) && netErr.Timeout() {
						break
					}
					t.Fatalf("앉아 있던 연결이 끊겼다: %v", err)
				}
			}

			// b 의 세션으로 새 연결이 재접속하면 정상적으로 이어받는다
			back := dialWS[rawEnvelope](t, url)
			defer back.conn.Close()
			rawRejoin(t, &back, hub, sessionB)
			back.waitMatch(t, "재접속 스냅샷", func(m rawEnvelope) bool { return !strings.HasSuffix(m.Type, "session_expired") })
		})
	}
}

// TestRejoinWhileWaitingClosesRoom 상대를 기다리던 사람이 새 연결로 돌아오면 옛 대기방은 사라지고,
// 다시 입장한 뒤 다음 사람과 정상적으로 짝지어진다. 세션만 지우면 주인 없는 대기방과 짝지어진다.
func TestRejoinWhileWaitingClosesRoom(t *testing.T) {
	for _, hub := range rejoinHubs {
		if !hub.twoPlayer {
			continue
		}
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServer(t, hub)
			defer cleanup()

			waiting := dialWS[rawEnvelope](t, url)
			defer waiting.conn.Close()
			oldSession := rawJoin(t, &waiting, hub, "가")

			back := dialWS[rawEnvelope](t, url)
			defer back.conn.Close()
			rawRejoin(t, &back, hub, oldSession)
			back.waitMatch(t, "세션 만료 응답", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "session_expired") })

			if rawJoin(t, &back, hub, "가") == oldSession {
				t.Fatal("다시 입장했는데 옛 세션을 그대로 받았다")
			}

			next := dialWS[rawEnvelope](t, url)
			defer next.conn.Close()
			rawJoin(t, &next, hub, "나")
			// 판이 시작되면 시작 알림이나 첫 스냅샷이 온다 (게임마다 둘 중 하나가 먼저다)
			started := func(m rawEnvelope) bool {
				return m.Type == hub.stateType || strings.HasSuffix(m.Type, "game_start")
			}
			next.waitMatch(t, "다음 입장자의 시작 알림", started)
			first := back.waitMatch(t, "다시 입장한 사람의 시작 알림", started)
			if p, _ := first.Payload.(map[string]interface{}); p["opponentConnected"] == false {
				t.Fatalf("짝지어진 상대가 접속해 있지 않다: %v", p)
			}
		})
	}
}

// TestJoinAgainAfterOpponentForfeit 상대가 유예 안에 돌아오지 않아 판이 끝나면,
// 남은 사람은 같은 연결로 곧바로 다시 입장할 수 있다 (프런트는 새로고침 없이 입장 화면으로 돌아간다)
func TestJoinAgainAfterOpponentForfeit(t *testing.T) {
	for _, hub := range rejoinHubs {
		if !hub.twoPlayer {
			continue
		}
		hub := hub
		t.Run(hub.name, func(t *testing.T) {
			t.Parallel()
			url, cleanup := rawServerWithGrace(t, hub, 50*time.Millisecond)
			defer cleanup()

			stay := dialWS[rawEnvelope](t, url)
			defer stay.conn.Close()
			oldSession := rawJoin(t, &stay, hub, "가")
			gone := dialWS[rawEnvelope](t, url)
			rawJoin(t, &gone, hub, "나")
			gone.conn.Close()

			stay.waitMatch(t, "세션 만료 통보", func(m rawEnvelope) bool { return strings.HasSuffix(m.Type, "session_expired") })
			if rawJoin(t, &stay, hub, "가") == oldSession {
				t.Fatal("다시 입장했는데 옛 세션을 그대로 받았다")
			}
		})
	}
}

// rejoinAfterOverVsBot 봇전을 끝까지 둔 뒤 새 연결로 재접속해, 스냅샷에 이어 같은 결과를 다시 받는지 본다
func rejoinAfterOverVsBot[M any](t *testing.T, url string, read func(M) (string, interface{}), decide func(M) *M,
	join M, rejoin func(session string) M, joinedType, stateType, overType string) {
	t.Helper()
	old := rematchWindow
	rematchWindow = 30 * time.Second
	defer func() { rematchWindow = old }()

	is := func(want string) func(M) bool {
		return func(m M) bool { typ, _ := read(m); return typ == want }
	}

	c := dialWS[M](t, url)
	defer c.conn.Close()
	c.send(t, join)
	_, joined := read(c.waitMatch(t, joinedType, is(joinedType)))
	session := asPayloadMap(t, joined)["sessionId"].(string)

	var first []byte
	deadline := time.Now().Add(20 * time.Second)
	for first == nil && time.Now().Before(deadline) {
		msg := c.waitMatch(t, "봇전 진행", func(M) bool { return true })
		if typ, payload := read(msg); typ == overType {
			first, _ = json.Marshal(payload)
			break
		}
		if reply := decide(msg); reply != nil {
			c.send(t, *reply)
		}
	}
	if first == nil {
		t.Fatal("봇전이 끝나지 않았다")
	}

	back := dialWS[M](t, url)
	defer back.conn.Close()
	back.send(t, rejoin(session))
	back.waitMatch(t, stateType, is(stateType))
	_, payload := read(back.waitMatch(t, overType, is(overType)))
	again, _ := json.Marshal(payload)
	if string(again) != string(first) {
		t.Fatalf("다시 받은 결과가 다르다\n처음: %s\n재접속: %s", first, again)
	}
}

func TestRejoinAfterOverOM(t *testing.T) {
	_, url, cleanup := newOMTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := newOMBrain(rand.New(rand.NewSource(42)))
	rejoinAfterOverVsBot(t, url,
		func(m OMMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		OMMessage{Type: OMMsgJoinGame, Payload: OMJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) OMMessage {
			return OMMessage{Type: OMMsgRejoinGame, Payload: OMRejoinGamePayload{SessionID: session}}
		},
		string(OMMsgPlayerJoined), string(OMMsgGameState), string(OMMsgGameOver))
}

func TestRejoinAfterOverRV(t *testing.T) {
	_, url, cleanup := newRVTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := newRVBrain(rand.New(rand.NewSource(42)))
	rejoinAfterOverVsBot(t, url,
		func(m RVMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		RVMessage{Type: RVMsgJoinGame, Payload: RVJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) RVMessage {
			return RVMessage{Type: RVMsgRejoinGame, Payload: RVRejoinGamePayload{SessionID: session}}
		},
		string(RVMsgPlayerJoined), string(RVMsgGameState), string(RVMsgGameOver))
}

func TestRejoinAfterOverSM(t *testing.T) {
	_, url, cleanup := newSMTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := newSMBrain(rand.New(rand.NewSource(8)))
	rejoinAfterOverVsBot(t, url,
		func(m SMMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		SMMessage{Type: SMMsgJoinGame, Payload: SMJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) SMMessage {
			return SMMessage{Type: SMMsgRejoinGame, Payload: SMRejoinGamePayload{SessionID: session}}
		},
		string(SMMsgPlayerJoined), string(SMMsgGameState), string(SMMsgGameOver))
}

func TestRejoinAfterOverCK(t *testing.T) {
	_, url, cleanup := newCKTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := newCKBrain(rand.New(rand.NewSource(11)))
	rejoinAfterOverVsBot(t, url,
		func(m CKMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		CKMessage{Type: CKMsgJoinGame, Payload: CKJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) CKMessage {
			return CKMessage{Type: CKMsgRejoinGame, Payload: CKRejoinGamePayload{SessionID: session}}
		},
		string(CKMsgPlayerJoined), string(CKMsgGameState), string(CKMsgGameOver))
}

func TestRejoinAfterOverCS(t *testing.T) {
	_, url, cleanup := newCSTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := &csBrain{}
	rejoinAfterOverVsBot(t, url,
		func(m CSMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		CSMessage{Type: CSMsgJoinGame, Payload: CSJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) CSMessage {
			return CSMessage{Type: CSMsgRejoinGame, Payload: CSRejoinGamePayload{SessionID: session}}
		},
		string(CSMsgPlayerJoined), string(CSMsgGameState), string(CSMsgGameOver))
}

func TestRejoinAfterOverGS(t *testing.T) {
	_, url, cleanup := newGSTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := newGSBrain(rand.New(rand.NewSource(42)))
	rejoinAfterOverVsBot(t, url,
		func(m GSMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		GSMessage{Type: GSMsgJoinGame, Payload: GSJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) GSMessage {
			return GSMessage{Type: GSMsgRejoinGame, Payload: GSRejoinGamePayload{SessionID: session}}
		},
		string(GSMsgPlayerJoined), string(GSMsgGameState), string(GSMsgGameOver))
}

func TestRejoinAfterOverLC(t *testing.T) {
	_, url, cleanup := newLCTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := &lcBrain{}
	rejoinAfterOverVsBot(t, url,
		func(m LCMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		LCMessage{Type: LCMsgJoinGame, Payload: LCJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) LCMessage {
			return LCMessage{Type: LCMsgRejoinGame, Payload: LCRejoinGamePayload{SessionID: session}}
		},
		string(LCMsgPlayerJoined), string(LCMsgGameState), string(LCMsgGameOver))
}

func TestRejoinAfterOverOT(t *testing.T) {
	_, url, cleanup := newOTTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := &otBrain{}
	rejoinAfterOverVsBot(t, url,
		func(m OTMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		OTMessage{Type: OTMsgJoinGame, Payload: OTJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) OTMessage {
			return OTMessage{Type: OTMsgRejoinGame, Payload: OTRejoinGamePayload{SessionID: session}}
		},
		string(OTMsgPlayerJoined), string(OTMsgGameState), string(OTMsgGameOver))
}

func TestRejoinAfterOverQD(t *testing.T) {
	_, url, cleanup := newQDTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	brain := &qdBrain{}
	rejoinAfterOverVsBot(t, url,
		func(m QDMessage) (string, interface{}) { return string(m.Type), m.Payload },
		brain.decide,
		QDMessage{Type: QDMsgJoinGame, Payload: QDJoinGamePayload{PlayerName: "사람", VsBot: true}},
		func(session string) QDMessage {
			return QDMessage{Type: QDMsgRejoinGame, Payload: QDRejoinGamePayload{SessionID: session}}
		},
		string(QDMsgPlayerJoined), string(QDMsgGameState), string(QDMsgGameOver))
}

// 쇼텐토텐과 지킬 앤 하이드는 봇 두뇌가 메시지 단위가 아니라 사람전 드라이버로 완주한다

func TestRejoinAfterOverST(t *testing.T) {
	old := rematchWindow
	rematchWindow = 30 * time.Second
	defer func() { rematchWindow = old }()

	_, url, cleanup := newSTTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	clients, sessions, states := startSTGameWithMode(t, url, "")
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	stPlayToGameOver(t, clients, states)

	back := stDial(t, url)
	defer back.conn.Close()
	back.send(t, STMessage{Type: STMsgRejoinGame, Payload: STRejoinGamePayload{SessionID: sessions[1]}})
	back.waitFor(t, STMsgGameState)
	over := stPayloadMap(t, back.waitFor(t, STMsgGameOver))
	if over["reason"] == nil || over["reason"] == "" {
		t.Fatalf("다시 받은 결과에 사유가 없다: %v", over)
	}
}

func TestRejoinAfterOverJH(t *testing.T) {
	old := rematchWindow
	rematchWindow = 30 * time.Second
	defer func() { rematchWindow = old }()

	_, url, cleanup := newJHTestServer(t, defaultDisconnectGrace)
	defer cleanup()
	clients, sessions, states := startJHGame(t, url)
	defer func() {
		for _, c := range clients {
			c.conn.Close()
		}
	}()
	done := make(chan string, 2)
	for i, c := range clients {
		bot := &jhWsBot{conn: c.conn, rng: rand.New(rand.NewSource(int64(i + 7))), done: done}
		go bot.run(states[i])
	}
	for range clients {
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatal("사람전 완주 실패")
		}
	}

	back := jhDial(t, url)
	defer back.conn.Close()
	back.send(t, JHMessage{Type: JHMsgRejoinGame, Payload: JHRejoinGamePayload{SessionID: sessions[1]}})
	back.waitFor(t, JHMsgGameState)
	over := jhPayloadMap(t, back.waitFor(t, JHMsgGameOver))
	if over["reason"] == nil || over["reason"] == "" {
		t.Fatalf("다시 받은 결과에 사유가 없다: %v", over)
	}
}
