package server

import (
	"fmt"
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
//   - 조용할 때 온 첫 건은 원래 모습 그대로 바로 보낸다.
//   - 그 뒤 digestWindow 동안 들어온 건은 세어 두었다가 창이 끝날 때 요약 한 건으로 보낸다.
//   - 묶음이 쓰는 발송은 최근 24시간에 digestDailyBudget 건으로 막아, 나머지를
//     게임 시작 알림 몫으로 남긴다. 몫을 다 쓰면 세기만 하고 다음 창으로 넘긴다.
const (
	digestWindow      = 10 * time.Minute
	digestDailyBudget = 100
	digestBudgetSpan  = 24 * time.Hour

	// digestMaxKeys 묶음 하나가 따로 세는 IP·지역 가짓수 상한. 넘는 건 건수에만 더한다.
	digestMaxKeys = 200
	// digestTopN 요약 본문에 이름을 적는 지역·게임 수. 나머지는 "외 N곳"으로 줄인다.
	digestTopN = 5
)

type notifyDigest struct {
	mu sync.Mutex

	window time.Duration
	budget int

	// 테스트에서 바꿔 끼우는 자리
	now   func() time.Time
	send  func(title, message string)
	after func(d time.Duration, f func())

	open  bool        // 묶음 창이 열려 있다 (타이머가 걸려 있다)
	since time.Time   // 지금 쌓인 건의 시작 시각
	sent  []time.Time // 최근 digestBudgetSpan 안에 묶음이 쓴 발송 시각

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
		now:    time.Now,
		send:   send,
		after:  func(wait time.Duration, f func()) { time.AfterFunc(wait, f) },
	}
	d.clear()
	return d
}

// digest 운영 알림 묶음. 발송은 notify 가 맡는다.
var digest = newNotifyDigest(digestWindow, digestDailyBudget, notify)

// notifyJoin 사람이 방에 들어온 알림. 조용할 때는 바로, 몰릴 때는 요약으로 간다.
func notifyJoin(game, message string) {
	if ntfyTopic == "" {
		return
	}
	digest.join(game, message)
}

// notifyVisit 사람 접속 알림. 조용할 때는 바로, 몰릴 때는 요약으로 간다.
func notifyVisit(rec VisitRecord) {
	if ntfyTopic == "" {
		return
	}
	digest.visit(rec)
}

func (d *notifyDigest) join(game, message string) {
	d.add(game+" 참가", message, func() {
		d.joins++
		countKey(d.joinGames, game)
	})
}

func (d *notifyDigest) visit(rec VisitRecord) {
	d.add("나인드래곤즈 접속", visitMessage(rec), func() {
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

// add 알림 한 건을 받는다. 창이 닫혀 있고 몫이 남았으면 그대로 보내고,
// 아니면 collect 로 세어 둔다. collect 는 잠금을 쥔 채로 불린다.
func (d *notifyDigest) add(title, message string, collect func()) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.open {
		d.open = true
		d.since = d.now()
		d.after(d.window, d.flush)
		if d.takeBudget() {
			d.send(title, message)
			return
		}
	}
	collect()
}

// flush 창이 끝났을 때 불린다. 쌓인 것이 없으면 창을 닫고, 있으면 요약을 보낸 뒤
// 창을 이어 간다. 몫이 없으면 쌓인 것을 그대로 들고 다음 창으로 넘어간다.
func (d *notifyDigest) flush() {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.visits+d.joins == 0 {
		d.open = false
		return
	}
	if d.takeBudget() {
		title, message := d.summary()
		d.send(title, message)
		d.clear()
		d.since = d.now()
	}
	d.after(d.window, d.flush)
}

// takeBudget 최근 24시간 발송이 몫 안이면 한 건을 쓰고 true 를 돌려준다
func (d *notifyDigest) takeBudget() bool {
	now := d.now()
	cutoff := now.Add(-digestBudgetSpan)
	kept := d.sent[:0]
	for _, t := range d.sent {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	d.sent = kept
	if len(d.sent) >= d.budget {
		return false
	}
	d.sent = append(d.sent, now)
	return true
}

func (d *notifyDigest) clear() {
	d.visits = 0
	d.visitIPs = make(map[string]struct{})
	d.visitPlaces = make(map[string]int)
	d.joins = 0
	d.joinGames = make(map[string]int)
}

// summary 쌓인 건을 알림 한 건으로 만든다
func (d *notifyDigest) summary() (title, message string) {
	minutes := int(d.now().Sub(d.since).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	title = fmt.Sprintf("나인드래곤즈 최근 %d분", minutes)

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
