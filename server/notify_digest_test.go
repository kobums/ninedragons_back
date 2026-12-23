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

const testDigestWindow = 10 * time.Minute

// digestHarness 시계·발송·타이머를 손으로 움직이는 묶음.
// 타이머는 실제로 걸지 않고 넘어온 대기 시간과 콜백을 들고 있다가 advance 가 터뜨린다.
type digestHarness struct {
	t     *testing.T
	d     *notifyDigest
	clock time.Time
	sent  []sentNotice

	timerDue time.Time
	timerFn  func()
}

func newDigestHarness(t *testing.T, budget int) *digestHarness {
	h := &digestHarness{t: t, clock: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)}
	h.d = newNotifyDigest(testDigestWindow, budget, func(title, message string) {
		h.sent = append(h.sent, sentNotice{title, message})
	})
	h.d.now = func() time.Time { return h.clock }
	h.d.after = func(wait time.Duration, f func()) {
		if h.timerFn != nil {
			t.Fatalf("타이머가 걸려 있는데 또 걸었다")
		}
		if wait != testDigestWindow {
			t.Fatalf("타이머 대기 시간이 창 길이와 다르다: %v", wait)
		}
		h.timerDue, h.timerFn = h.clock.Add(wait), f
	}
	return h
}

func (h *digestHarness) visit(ip, city string) {
	h.d.visit(VisitRecord{IP: ip, City: city, Path: "/stats"})
}

func (h *digestHarness) join(game string) {
	h.d.join(game, "철수 입장 (1/2)")
}

// advance 시간을 보내며 그 사이에 끝나는 타이머를 제때 터뜨린다
func (h *digestHarness) advance(span time.Duration) {
	target := h.clock.Add(span)
	for h.timerFn != nil && !h.timerDue.After(target) {
		f := h.timerFn
		h.clock, h.timerFn = h.timerDue, nil
		f()
	}
	h.clock = target
}

func (h *digestHarness) wantSent(n int, why string) {
	h.t.Helper()
	if len(h.sent) != n {
		h.t.Fatalf("%s: 발송 %d건을 기대했는데 %d건 %+v", why, n, len(h.sent), h.sent)
	}
}

func TestDigestFirstEventGoesOutAsIs(t *testing.T) {
	h := newDigestHarness(t, 100)
	h.visit("192.0.2.1", "서울")

	h.wantSent(1, "조용할 때 온 첫 건은 바로 간다")
	if h.sent[0].title != "나인드래곤즈 접속" || !strings.Contains(h.sent[0].message, "192.0.2.1") {
		t.Fatalf("원래 모습 그대로 가야 한다: %+v", h.sent[0])
	}
	if h.timerFn != nil {
		t.Fatal("쌓인 것이 없으면 타이머를 걸지 않는다")
	}
}

// 참가하는 사람은 직전에 접속 기록을 남긴다. 그래도 참가 알림은 바로 가야 한다.
func TestDigestJoinRightAfterVisitIsNotDelayed(t *testing.T) {
	h := newDigestHarness(t, 100)
	h.visit("192.0.2.1", "서울")
	h.advance(2 * time.Second)
	h.join("오목")

	h.wantSent(2, "접속과 참가는 따로 본다")
	if got := h.sent[1]; got.title != "오목 참가" || got.message != "철수 입장 (1/2)" {
		t.Fatalf("참가 알림은 이름과 자리가 담긴 원래 모습이어야 한다: %+v", got)
	}
}

func TestDigestBundlesBurstIntoOneSummary(t *testing.T) {
	h := newDigestHarness(t, 100)
	h.visit("192.0.2.1", "서울") // 바로
	for i := 0; i < 20; i++ {
		h.visit("192.0.2.1", "서울")
	}
	h.visit("192.0.2.2", "대전")
	h.join("오목") // 바로
	for i := 0; i < 3; i++ {
		h.join("오목")
	}
	h.join("쿼리도")
	h.wantSent(2, "몰린 건은 바로 보내지 않는다")

	h.advance(testDigestWindow)
	h.wantSent(3, "창이 끝나면 요약 한 건")
	got := h.sent[2]
	want := "접속 21건, IP 2개\n서울 20, 대전 1\n참가 4건\n오목 3, 쿼리도 1"
	if got.title != "나인드래곤즈 최근 10분" || got.message != want {
		t.Fatalf("요약이 다르다:\n제목 %q\n본문 %q\n기대 %q", got.title, got.message, want)
	}

	h.advance(time.Hour)
	h.wantSent(3, "조용해지면 더 보내지 않는다")
	if h.timerFn != nil {
		t.Fatal("조용해지면 타이머도 남지 않는다")
	}
}

func TestDigestSameKindGoesOutAgainAfterQuietWindow(t *testing.T) {
	h := newDigestHarness(t, 100)
	h.join("오목") // 바로
	h.advance(testDigestWindow - time.Second)
	h.join("체커") // 같은 종류가 창 안에 또 왔다: 센다
	h.wantSent(1, "창 안의 같은 종류는 묶는다")

	h.advance(testDigestWindow)
	h.wantSent(2, "센 건은 요약으로 간다")
	if h.sent[1].message != "참가 1건\n체커 1" {
		t.Fatalf("요약 본문이 다르다: %q", h.sent[1].message)
	}

	h.join("사목") // 마지막 참가 뒤로 창 길이만큼 조용했다: 다시 바로
	h.wantSent(3, "조용했다가 온 건은 다시 바로 간다")
	if h.sent[2].title != "사목 참가" {
		t.Fatalf("got %+v", h.sent[2])
	}
}

func TestDigestOneSummaryPerWindowWhileBusy(t *testing.T) {
	h := newDigestHarness(t, 100)
	for minute := 0; minute <= 30; minute++ { // 1분마다 접속, 30분 동안
		h.visit("192.0.2.1", "서울")
		h.advance(time.Minute)
	}
	h.advance(testDigestWindow)

	// 바로 1건 + 10분마다 요약 1건씩 3건. 건마다 보냈다면 31건이다.
	h.wantSent(4, "몰리는 동안에는 창마다 요약 한 건")
	for _, s := range h.sent[1:] {
		if s.title != "나인드래곤즈 최근 10분" || s.message != "접속 10건, IP 1개\n서울 10" {
			t.Fatalf("창마다 새로 세어야 한다: %+v", s)
		}
	}
}

func TestDigestBudgetLeavesRoomForGameStarts(t *testing.T) {
	h := newDigestHarness(t, 3)
	for minute := 0; minute <= 50; minute++ {
		h.visit("192.0.2.1", "서울")
		h.advance(time.Minute)
	}
	// 0분 바로, 11분·21분 요약으로 몫 3건을 다 썼다. 31분·41분 요약은 나가지 못한다.
	h.wantSent(3, "묶음은 하루 몫을 넘겨 보내지 않는다")

	// 몫이 없는 동안 쌓인 건은 버리지 않고, 몫이 돌아오면 한 건으로 나간다.
	// 첫 발송(0분)이 24시간을 넘기는 1441분에 타이머가 끝나며 나간다.
	h.advance(24 * time.Hour)
	h.wantSent(4, "몫이 돌아오면 밀린 요약이 나간다")
	last := h.sent[3]
	if last.message != "접속 30건, IP 1개\n서울 30" {
		t.Fatalf("21분부터 50분까지 30건이 요약에 들어가야 한다: %q", last.message)
	}
	if last.title != "나인드래곤즈 최근 23시간 40분" {
		t.Fatalf("제목의 기간은 실제로 쌓인 시간이어야 한다: %q", last.title)
	}
}

// 드문드문 오는 건이 몫을 다 써서 요약이 못 나가는 일이 없어야 한다
func TestDigestImmediateSendsUseAtMostHalfTheBudget(t *testing.T) {
	h := newDigestHarness(t, 4)
	for i := 0; i < 4; i++ { // 창 길이만큼 띄워 오는 접속: 매번 "조용할 때 온 건"이다
		h.visit("192.0.2.1", "서울")
		h.advance(testDigestWindow)
	}
	h.advance(testDigestWindow)

	// 바로 2건(몫의 절반) + 나머지 2건은 각각 요약으로
	h.wantSent(4, "바로 보내는 건은 몫의 절반까지")
	titles := []string{h.sent[0].title, h.sent[1].title, h.sent[2].title, h.sent[3].title}
	want := []string{"나인드래곤즈 접속", "나인드래곤즈 접속", "나인드래곤즈 최근 10분", "나인드래곤즈 최근 10분"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", titles, want)
	}
}

// 실제 타이머로도 창이 끝나면 요약이 나가고, 조용해지면 멈춘다
func TestDigestRealTimerFlushes(t *testing.T) {
	var mu sync.Mutex
	var sent []sentNotice
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(sent)
	}
	const window = 300 * time.Millisecond
	d := newNotifyDigest(window, 100, func(title, message string) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentNotice{title, message})
	})
	d.join("오목", "철수 입장 (1/2)") // 바로
	d.join("오목", "영희 입장 (2/2)") // 요약으로
	if count() != 1 {
		t.Skip("두 호출 사이에 창 길이만큼 멈췄다 (아주 느린 환경)")
	}

	deadline := time.Now().Add(5 * time.Second)
	for count() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(2 * window) // 조용한 창이 지나도 더 보내지 않는다

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 || sent[0].title != "오목 참가" || sent[1].message != "참가 1건\n오목 1" {
		t.Fatalf("바로 1건 + 요약 1건이어야 한다: %+v", sent)
	}
}

// 여러 고루틴이 한꺼번에 넣어도 건이 사라지거나 두 번 세어지지 않는다
func TestDigestConcurrentAddsLoseNothing(t *testing.T) {
	var mu sync.Mutex
	var sent []sentNotice
	d := newNotifyDigest(time.Millisecond, 1<<30, func(title, message string) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentNotice{title, message})
	})

	const workers, each = 8, 500
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				d.join("오목", "철수 입장 (1/2)")
			}
		}()
	}
	wg.Wait()
	time.Sleep(50 * time.Millisecond) // 마지막 요약이 나갈 시간

	d.mu.Lock()
	left := d.joins
	d.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	total := left
	for _, s := range sent {
		if s.title == "오목 참가" {
			total++
			continue
		}
		var n int
		if _, err := fmt.Sscanf(s.message, "참가 %d건", &n); err != nil {
			t.Fatalf("요약 본문을 읽지 못했다: %q", s.message)
		}
		total += n
	}
	if total != workers*each {
		t.Fatalf("넣은 %d건 중 %d건만 셌다 (발송 %d건, 남은 %d건)", workers*each, total, len(sent), left)
	}
}

func TestSpanLabel(t *testing.T) {
	cases := []struct {
		span time.Duration
		want string
	}{
		{0, "1분"},
		{10 * time.Minute, "10분"},
		{59*time.Minute + 20*time.Second, "59분"},
		{60 * time.Minute, "1시간"},
		{90 * time.Minute, "1시간 30분"},
		{24 * time.Hour, "24시간"},
	}
	for _, c := range cases {
		if got := spanLabel(c.span); got != c.want {
			t.Errorf("spanLabel(%v) = %q, want %q", c.span, got, c.want)
		}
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
// 보내면 하루 한도를 다시 먼저 쓰게 되므로, 소스의 notify 호출을 모두 훑어 막는다.
// 제목은 같은 줄의 문자열 리터럴이어야 한다 (변수나 줄바꿈 뒤 인자는 검사할 수 없다).
func TestImmediateNotifyIsOnlyForGameStart(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`\bnotify\(([^\n]*)`)
	startTitle := regexp.MustCompile(`^"[^"]*시작",`)
	starts, joins := 0, 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			if strings.HasPrefix(m[1], "title, message string)") {
				continue // notify 의 정의
			}
			if !startTitle.MatchString(m[1]) {
				t.Errorf("%s: notify(%s 는 바로 발송이다. 제목은 \"…시작\" 리터럴만 되고, 참가는 notifyJoin, 접속은 notifyVisit 을 쓴다", f, m[1])
				continue
			}
			starts++
		}
		joins += strings.Count(string(src), "notifyJoin(\"")
	}
	if starts == 0 || joins == 0 {
		t.Errorf("호출을 찾지 못했다 (검사 패턴 확인): 시작 %d, 참가 %d", starts, joins)
	}
}
