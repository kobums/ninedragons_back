package server

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type sentNotice struct{ title, message string }

// digestHarness 시계·발송·타이머를 손으로 움직이는 묶음
type digestHarness struct {
	d      *notifyDigest
	clock  time.Time
	sent   []sentNotice
	timers int // 걸려 있는 타이머 수 (0 또는 1 이어야 한다)
}

func newDigestHarness(budget int) *digestHarness {
	h := &digestHarness{clock: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	h.d = newNotifyDigest(10*time.Minute, budget, func(title, message string) {
		h.sent = append(h.sent, sentNotice{title, message})
	})
	h.d.now = func() time.Time { return h.clock }
	h.d.after = func(time.Duration, func()) { h.timers++ }
	return h
}

func (h *digestHarness) visit(ip, city string) {
	h.d.visit(VisitRecord{IP: ip, City: city, Path: "/stats"})
}

func (h *digestHarness) join(game string) {
	h.d.join(game, "철수 입장 (1/2)")
}

// endWindow 창 길이만큼 시간을 보내고 걸린 타이머를 터뜨린다
func (h *digestHarness) endWindow(t *testing.T) {
	t.Helper()
	if h.timers != 1 {
		t.Fatalf("걸린 타이머는 하나여야 한다: %d", h.timers)
	}
	h.timers--
	h.clock = h.clock.Add(10 * time.Minute)
	h.d.flush()
}

func TestDigestFirstEventGoesOutAsIs(t *testing.T) {
	h := newDigestHarness(100)
	h.visit("1.1.1.1", "서울")

	if len(h.sent) != 1 || h.sent[0].title != "나인드래곤즈 접속" || !strings.Contains(h.sent[0].message, "1.1.1.1") {
		t.Fatalf("조용할 때 온 첫 건은 원래 모습으로 바로 가야 한다: %+v", h.sent)
	}
}

func TestDigestBundlesBurstIntoOneSummary(t *testing.T) {
	h := newDigestHarness(100)
	h.visit("1.1.1.1", "서울")
	for i := 0; i < 20; i++ {
		h.visit("1.1.1.1", "서울")
	}
	h.visit("2.2.2.2", "대전")
	for i := 0; i < 3; i++ {
		h.join("오목")
	}
	h.join("쿼리도")

	if len(h.sent) != 1 {
		t.Fatalf("창이 열린 동안에는 더 보내지 않는다: %d건", len(h.sent))
	}
	h.endWindow(t)

	if len(h.sent) != 2 {
		t.Fatalf("창이 끝나면 요약 한 건: %d건", len(h.sent))
	}
	got := h.sent[1]
	want := "접속 21건, IP 2개\n서울 20, 대전 1\n참가 4건\n오목 3, 쿼리도 1"
	if got.title != "나인드래곤즈 최근 10분" || got.message != want {
		t.Fatalf("요약이 다르다:\n제목 %q\n본문 %q\n기대 %q", got.title, got.message, want)
	}
}

func TestDigestWindowClosesWhenQuiet(t *testing.T) {
	h := newDigestHarness(100)
	h.join("오목")
	h.endWindow(t) // 쌓인 것이 없으니 요약 없이 창이 닫힌다

	if len(h.sent) != 1 || h.timers != 0 {
		t.Fatalf("조용하면 요약도 타이머도 없어야 한다: sent=%d timers=%d", len(h.sent), h.timers)
	}
	h.join("체커")
	if len(h.sent) != 2 || h.sent[1].title != "체커 참가" {
		t.Fatalf("창이 닫힌 뒤 첫 건은 다시 바로 간다: %+v", h.sent)
	}
}

func TestDigestKeepsBundlingWhileBusy(t *testing.T) {
	h := newDigestHarness(100)
	h.visit("1.1.1.1", "서울") // 바로
	for round := 0; round < 3; round++ {
		h.visit("1.1.1.1", "서울")
		h.endWindow(t)
	}
	// 바로 1건 + 창마다 요약 1건: 건마다 보내지 않는다
	if len(h.sent) != 4 {
		t.Fatalf("창마다 요약 한 건씩이어야 한다: %d건", len(h.sent))
	}
	for _, s := range h.sent[1:] {
		if s.message != "접속 1건, IP 1개\n서울 1" {
			t.Fatalf("창마다 새로 세어야 한다: %q", s.message)
		}
	}
}

func TestDigestBudgetLeavesRoomForGameStarts(t *testing.T) {
	h := newDigestHarness(3)
	h.visit("1.1.1.1", "서울") // 1건째
	for round := 0; round < 5; round++ {
		h.visit("1.1.1.1", "서울")
		h.endWindow(t)
	}
	if len(h.sent) != 3 {
		t.Fatalf("묶음은 하루 몫을 넘겨 보내지 않는다: %d건", len(h.sent))
	}

	// 몫이 없는 동안 쌓인 건은 버리지 않고, 몫이 돌아오면 한 건으로 나간다
	h.clock = h.clock.Add(24 * time.Hour)
	h.endWindow(t)
	if len(h.sent) != 4 {
		t.Fatalf("몫이 돌아오면 밀린 요약이 나가야 한다: %d건", len(h.sent))
	}
	last := h.sent[3]
	if !strings.HasPrefix(last.message, "접속 3건, IP 1개") {
		t.Fatalf("밀린 건수가 요약에 들어가야 한다: %q", last.message)
	}
	if !regexp.MustCompile(`^나인드래곤즈 최근 \d+분$`).MatchString(last.title) || last.title == "나인드래곤즈 최근 10분" {
		t.Fatalf("제목의 기간은 실제로 쌓인 시간이어야 한다: %q", last.title)
	}
}

func TestDigestFirstEventWithoutBudgetIsCounted(t *testing.T) {
	h := newDigestHarness(1)
	h.join("오목") // 몫 1건 사용
	h.endWindow(t)
	h.join("체커") // 창은 닫혔지만 몫이 없다: 버리지 않고 센다

	if len(h.sent) != 1 || h.timers != 1 {
		t.Fatalf("몫이 없으면 보내지 않고 창만 연다: sent=%d timers=%d", len(h.sent), h.timers)
	}
	h.clock = h.clock.Add(24 * time.Hour)
	h.endWindow(t)
	if len(h.sent) != 2 || h.sent[1].message != "참가 1건\n체커 1" {
		t.Fatalf("세어 둔 건이 요약으로 나가야 한다: %+v", h.sent)
	}
}

// 실제 타이머로도 창이 끝나면 요약이 나가고, 조용해지면 멈춘다
func TestDigestRealTimerFlushes(t *testing.T) {
	var mu sync.Mutex
	var sent []sentNotice
	d := newNotifyDigest(30*time.Millisecond, 100, func(title, message string) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentNotice{title, message})
	})
	d.join("오목", "철수 입장 (1/2)")
	d.join("오목", "영희 입장 (2/2)")
	d.visit(VisitRecord{IP: "1.1.1.1", City: "서울", Path: "/stats"})

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(sent)
		mu.Unlock()
		if n >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // 조용한 창이 몇 번 지나도 더 보내지 않는다

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 || sent[0].title != "오목 참가" {
		t.Fatalf("바로 1건 + 요약 1건이어야 한다: %+v", sent)
	}
	if sent[1].message != "접속 1건, IP 1개\n서울 1\n참가 1건\n오목 1" {
		t.Fatalf("요약 본문이 다르다: %q", sent[1].message)
	}
}

func TestTopCountsTruncates(t *testing.T) {
	m := map[string]int{}
	for i := 0; i < 8; i++ {
		m[fmt.Sprintf("도시%d", i)] = 10 - i
	}
	got := topCounts(m, "곳")
	want := "도시0 10, 도시1 9, 도시2 8, 도시3 7, 도시4 6, 외 3곳"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestCountKeyCapsDistinctNames(t *testing.T) {
	m := map[string]int{}
	for i := 0; i < digestMaxKeys+50; i++ {
		countKey(m, fmt.Sprintf("곳%d", i))
	}
	if len(m) != digestMaxKeys+1 || m["그 밖"] != 50 {
		t.Fatalf("가짓수 상한을 넘으면 한데 모아야 한다: len=%d 그 밖=%d", len(m), m["그 밖"])
	}
}

func TestVisitPlaceFallsBack(t *testing.T) {
	cases := []struct {
		rec  VisitRecord
		want string
	}{
		{VisitRecord{City: "서울", Region: "서울특별시", Country: "대한민국"}, "서울"},
		{VisitRecord{Region: "경기도", Country: "대한민국"}, "경기도"},
		{VisitRecord{Country: "대한민국"}, "대한민국"},
		{VisitRecord{}, "위치 모름"},
	}
	for _, c := range cases {
		if got := visitPlace(c.rec); got != c.want {
			t.Errorf("visitPlace(%+v) = %q, want %q", c.rec, got, c.want)
		}
	}
}

// 바로 보내는 notify 는 게임 시작에만 쓴다. 새 게임을 넣을 때 참가 알림을 notify 로
// 보내면 하루 한도를 다시 먼저 쓰게 되므로, 호출 제목을 훑어 막는다.
func TestImmediateNotifyIsOnlyForGameStart(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	immediate := regexp.MustCompile(`\bnotify\("([^"]*)"`)
	joins := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range immediate.FindAllStringSubmatch(string(src), -1) {
			if !strings.HasSuffix(m[1], "시작") {
				t.Errorf("%s: notify(%q) 는 바로 발송이다. 참가는 notifyJoin, 접속은 notifyVisit 을 쓴다", f, m[1])
			}
		}
		joins += strings.Count(string(src), "notifyJoin(\"")
	}
	if joins == 0 {
		t.Error("참가 알림 호출을 하나도 찾지 못했다 (검사 패턴 확인)")
	}
}
