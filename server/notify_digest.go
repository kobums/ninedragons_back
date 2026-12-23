package server

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// 접속·참가 알림 묶음
//
// 알림 서버(ntfy)는 보내는 쪽 IP 하나에 하루 발송 건수를 제한한다. 접속과 참가를
// 건마다 보내면 사람이 몰린 날 그 한도를 먼저 다 써서 게임 시작 알림까지 거부된다.
// 그래서 게임 시작은 바로 보내고(notify), 접속과 참가는 여기서 묶는다.
//
//   - 접속과 참가를 따로 본다. 같은 종류가 digestWindow 동안 없다가 온 건은 원래
//     모습 그대로 바로 보낸다. 참가하는 사람은 직전에 접속 기록을 남기므로, 종류를
//     나누지 않으면 참가 알림이 늘 접속 알림 뒤로 밀린다.
//   - 그 밖의 건은 세어 두었다가 digestWindow 뒤에 요약 한 건으로 보낸다.
//   - 묶음이 쓰는 발송은 최근 digestBudgetSpan 에 digestDailyBudget 건으로 막아,
//     나머지를 게임 시작 알림 몫으로 남긴다. 바로 보내는 건은 그 절반까지만 써서
//     요약 몫을 남긴다. 몫이 없으면 세기만 하고 다음 창으로 넘긴다.
//
// 몫과 쌓인 건수는 메모리에만 둔다. 서버를 다시 띄우면 몫이 새로 생기고 아직
// 요약하지 않은 건수는 사라진다. 알림은 운영 참고용이라 이 정도는 감수한다.
const (
	digestWindow      = 10 * time.Minute
	digestDailyBudget = 100
	digestBudgetSpan  = 24 * time.Hour

	// digestMaxKeys 묶음 하나가 따로 세는 IP·지역 가짓수 상한. 넘는 건 건수에만 더한다.
	digestMaxKeys = 200
	// digestTopN 요약 본문에 이름을 적는 지역·게임 수. 나머지는 "외 N곳"으로 줄인다.
	digestTopN = 5
)

type digestKind int

const (
	digestVisit digestKind = iota
	digestJoin
	digestKinds
)

type digestSend struct {
	at        time.Time
	immediate bool
}

type notifyDigest struct {
	mu sync.Mutex

	window time.Duration
	budget int
	span   time.Duration

	// 테스트에서 바꿔 끼우는 자리
	now   func() time.Time
	send  func(title, message string)
	after func(d time.Duration, f func())

	lastSeen [digestKinds]time.Time // 종류별로 마지막 건이 들어온 시각
	sent     []digestSend           // 최근 span 안에 묶음이 쓴 발송
	armed    bool                   // 요약 타이머가 걸려 있다
	since    time.Time              // 지금 쌓인 건 중 첫 건이 들어온 시각

	visits      int
	visitIPs    map[string]struct{}
	visitPlaces map[string]int
	joins       int
	joinGames   map[string]int
}

func newNotifyDigest(window time.Duration, budget int, send func(title, message string)) *notifyDigest {
	d := &notifyDigest{
		window: window,
		budget: budget,
		span:   digestBudgetSpan,
		now:    time.Now,
		send:   send,
		after:  func(wait time.Duration, f func()) { time.AfterFunc(wait, f) },
	}
	d.clear()
	return d
}

// opsDigest 운영 알림 묶음. 발송은 notify 가 맡는다.
var opsDigest = newNotifyDigest(digestWindow, digestDailyBudget, notify)

// notifyJoin 사람이 방에 들어온 알림. 조용할 때는 바로, 몰릴 때는 요약으로 간다.
func notifyJoin(game, message string) {
	if ntfyTopic == "" {
		return
	}
	opsDigest.join(game, message)
}

// notifyVisit 사람 접속 알림. 조용할 때는 바로, 몰릴 때는 요약으로 간다.
func notifyVisit(rec VisitRecord) {
	if ntfyTopic == "" {
		return
	}
	opsDigest.visit(rec)
}

func (d *notifyDigest) join(game, message string) {
	d.add(digestJoin, game+" 참가", message, func() {
		d.joins++
		countKey(d.joinGames, game)
	})
}

func (d *notifyDigest) visit(rec VisitRecord) {
	d.add(digestVisit, "나인드래곤즈 접속", visitMessage(rec), func() {
		d.visits++
		countKey(d.visitPlaces, visitPlace(rec))
		if len(d.visitIPs) < digestMaxKeys {
			d.visitIPs[rec.IP] = struct{}{}
		}
	})
}

// visitPlace 요약에 적을 접속 위치: 도시 → 지역 → 나라 순으로 아는 것
func visitPlace(rec VisitRecord) string {
	for _, v := range []string{rec.City, rec.Region, rec.Country} {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return "위치 모름"
}

// countKey 가짓수 상한 안에서만 새 이름을 만든다
func countKey(m map[string]int, key string) {
	if _, ok := m[key]; !ok && len(m) >= digestMaxKeys {
		key = "그 밖"
	}
	m[key]++
}

// add 알림 한 건을 받는다. 같은 종류가 한동안 없었고 몫이 남았으면 그대로 보내고,
// 아니면 collect 로 세어 둔 뒤 요약 타이머를 건다. collect 는 잠금을 쥔 채로 불린다.
func (d *notifyDigest) add(kind digestKind, title, message string, collect func()) {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	quiet := d.lastSeen[kind].IsZero() || now.Sub(d.lastSeen[kind]) >= d.window
	d.lastSeen[kind] = now

	if quiet && d.takeBudget(true) {
		d.send(title, message)
		return
	}
	if d.visits+d.joins == 0 {
		d.since = now
	}
	collect()
	d.arm()
}

// arm 요약 타이머를 건다. 이미 걸려 있으면 그대로 둔다.
func (d *notifyDigest) arm() {
	if d.armed {
		return
	}
	d.armed = true
	d.after(d.window, d.flush)
}

// flush 요약 타이머가 끝났을 때 불린다. 쌓인 건을 요약 한 건으로 보낸다.
// 몫이 없으면 쌓인 것을 그대로 들고 타이머를 다시 건다.
func (d *notifyDigest) flush() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.armed = false
	if d.visits+d.joins == 0 {
		return
	}
	if !d.takeBudget(false) {
		d.arm()
		return
	}
	title, message := d.summary()
	// 발송 결과는 돌려받지 않는다. 거부되면 무엇이 빠졌는지 로그로 알 수 있게 남긴다.
	log.Printf("[ntfy] 요약 발송: 접속 %d건, 참가 %d건", d.visits, d.joins)
	d.send(title, message)
	d.clear()
}

// takeBudget 최근 span 안의 발송이 몫 안이면 한 건을 쓰고 true 를 돌려준다.
// 바로 보내는 건(immediate)은 몫의 절반까지만 쓴다.
func (d *notifyDigest) takeBudget(immediate bool) bool {
	now := d.now()
	cutoff := now.Add(-d.span)
	kept := d.sent[:0]
	immediates := 0
	for _, s := range d.sent {
		if s.at.After(cutoff) {
			kept = append(kept, s)
			if s.immediate {
				immediates++
			}
		}
	}
	d.sent = kept

	if len(d.sent) >= d.budget {
		return false
	}
	if immediate && immediates >= d.budget/2 {
		return false
	}
	d.sent = append(d.sent, digestSend{at: now, immediate: immediate})
	return true
}

func (d *notifyDigest) clear() {
	d.since = time.Time{}
	d.visits = 0
	d.visitIPs = make(map[string]struct{})
	d.visitPlaces = make(map[string]int)
	d.joins = 0
	d.joinGames = make(map[string]int)
}

// summary 쌓인 건을 알림 한 건으로 만든다
func (d *notifyDigest) summary() (title, message string) {
	title = "나인드래곤즈 최근 " + spanLabel(d.now().Sub(d.since))

	var lines []string
	if d.visits > 0 {
		ips := fmt.Sprintf("IP %d개", len(d.visitIPs))
		if len(d.visitIPs) >= digestMaxKeys {
			ips += " 이상" // 상한까지만 따로 센다
		}
		lines = append(lines, fmt.Sprintf("접속 %d건, %s", d.visits, ips))
		lines = append(lines, topCounts(d.visitPlaces, "곳"))
	}
	if d.joins > 0 {
		lines = append(lines, fmt.Sprintf("참가 %d건", d.joins))
		lines = append(lines, topCounts(d.joinGames, "종"))
	}
	return title, strings.Join(lines, "\n")
}

// spanLabel 기간을 "10분", "2시간", "1시간 30분"처럼 적는다
func spanLabel(span time.Duration) string {
	minutes := int(span.Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	if minutes < 60 {
		return fmt.Sprintf("%d분", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d시간", minutes/60)
	}
	return fmt.Sprintf("%d시간 %d분", minutes/60, minutes%60)
}

// topCounts 건수가 많은 순(같으면 이름순)으로 digestTopN 개를 "이름 건수"로 잇고,
// 남은 가짓수는 "외 N곳"처럼 줄인다
func topCounts(m map[string]int, unit string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})

	shown := keys
	if len(shown) > digestTopN {
		shown = shown[:digestTopN]
	}
	parts := make([]string, 0, len(shown)+1)
	for _, k := range shown {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	if rest := len(keys) - len(shown); rest > 0 {
		parts = append(parts, fmt.Sprintf("외 %d%s", rest, unit))
	}
	return strings.Join(parts, ", ")
}
