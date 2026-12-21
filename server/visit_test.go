package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name   string
		xff    string
		realIP string
		remote string
		want   string
	}{
		{"XFF 단일", "1.2.3.4", "", "172.22.0.2:1234", "1.2.3.4"},
		{"XFF 다중은 첫 항목", "1.2.3.4, 10.0.0.1", "", "172.22.0.2:1234", "1.2.3.4"},
		{"X-Real-Ip 폴백", "", "5.6.7.8", "172.22.0.2:1234", "5.6.7.8"},
		{"RemoteAddr 폴백", "", "", "9.9.9.9:5555", "9.9.9.9"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/lobby", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.realIP != "" {
			r.Header.Set("X-Real-Ip", c.realIP)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s: clientIP = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestVisitNotifyMiddleware(t *testing.T) {
	var got []visitReq
	orig := recordVisit
	recordVisit = func(req visitReq) { got = append(got, req) }
	defer func() { recordVisit = orig }()

	handled := 0
	h := VisitNotify(func(w http.ResponseWriter, r *http.Request) { handled++ })

	send := func(path, ip, ua string) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-Forwarded-For", ip)
		if ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		h(httptest.NewRecorder(), r)
	}

	send("/ws/azul", "1.2.3.4", "Mozilla/5.0")
	send("/ws/azul", "1.2.3.4", "Mozilla/5.0")    // 같은 IP 재접속 — 다시 알림
	send("/lobby", "1.2.3.4", "Mozilla/5.0")      // 로비 폴링 — 적재는 되고 알림만 없음
	send("/ws/azul", "172.22.0.5", "Mozilla/5.0") // 내부 IP — 적재도 알림도 없음
	send("/ws/azul", "2.3.4.5", "Googlebot/2.1")  // 봇 — 적재는 되고 알림만 없음

	if handled != 5 {
		t.Fatalf("핸들러는 항상 실행되어야 한다: %d/5", handled)
	}
	if len(got) != 4 {
		t.Fatalf("외부 요청 4건이 적재되어야 한다: %d건 %v", len(got), got)
	}
	var notified []string
	for _, req := range got {
		if req.notify {
			notified = append(notified, req.path)
		}
	}
	if len(notified) != 2 || notified[0] != "/ws/azul" || notified[1] != "/ws/azul" {
		t.Fatalf("알림은 사람의 게임 접속마다 (로비 폴링 제외): %v", notified)
	}
}
