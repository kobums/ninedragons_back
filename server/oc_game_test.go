package server

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// ==================== 순수 규칙 테스트 (허브·타이머 비의존) ====================

func ocRNG() *rand.Rand { return rand.New(rand.NewSource(20261222)) }

// ocNewStarted Start 를 거친 게임 (덱·손패는 무작위)
func ocNewStarted(t *testing.T, n int, rng *rand.Rand) *OCGame {
	t.Helper()
	g := NewOCGame("t")
	for i := 0; i < n; i++ {
		if _, err := g.AddPlayer(fmt.Sprintf("P%d", i)); err != nil {
			t.Fatalf("AddPlayer: %v", err)
		}
	}
	if err := g.Start(rng); err != nil {
		t.Fatalf("Start: %v", err)
	}
	return g
}

// ocRigged 손패와 맨 위 카드를 직접 꽂아 넣은 결정적 게임. 나머지 카드는 전부
// 덱에 들어가 54장이 보존된다. 차례는 seat0, 방향은 시계 방향, 받을 카드 0.
func ocRigged(t *testing.T, hands [][]OCCard, top OCCard) *OCGame {
	t.Helper()
	g := NewOCGame("rig")
	used := map[OCCard]bool{top: true}
	for i, hand := range hands {
		if _, err := g.AddPlayer(fmt.Sprintf("P%d", i)); err != nil {
			t.Fatalf("AddPlayer: %v", err)
		}
		g.Players[i].Hand = append([]OCCard{}, hand...)
		for _, c := range hand {
			if used[c] {
				t.Fatalf("테스트 준비 오류: %s 중복", c)
			}
			used[c] = true
		}
	}
	deck := []OCCard{}
	for _, c := range ocFullDeck() {
		if !used[c] {
			deck = append(deck, c)
		}
	}
	g.Ready = true
	g.Deck = deck
	g.Discard = []OCCard{top}
	g.ActiveSuit = ocSuit(top)
	g.CurrentSeat = 0
	g.Direction = 1
	g.Phase = OCPhaseTurn
	g.StateSeq++
	if err := ocCheckInvariant(g); err != nil {
		t.Fatalf("테스트 준비 오류: %v", err)
	}
	return g
}

// ocCheckInvariant 매 행동 뒤에 지켜져야 하는 불변식.
//   - 모든 손패 + 덱 + 버린 더미 = 54장, 중복 없음
//   - 받을 카드가 있으면 맨 위는 공격 카드
//   - 맨 위가 조커면 activeSuit 는 "", 일반 카드면 그 무늬, 7 이면 네 무늬 중 하나
func ocCheckInvariant(g *OCGame) error {
	valid := map[OCCard]bool{}
	for _, c := range ocFullDeck() {
		valid[c] = true
	}
	seen := map[OCCard]int{}
	total := 0
	count := func(where string, cards []OCCard) error {
		for _, c := range cards {
			if !valid[c] {
				return fmt.Errorf("%s 에 없는 카드 %q", where, c)
			}
			seen[c]++
			total++
			if seen[c] > 1 {
				return fmt.Errorf("%s 에서 %s 중복", where, c)
			}
		}
		return nil
	}
	for _, p := range g.Players {
		if err := count(fmt.Sprintf("seat%d 손패", p.Seat), p.Hand); err != nil {
			return err
		}
	}
	if err := count("덱", g.Deck); err != nil {
		return err
	}
	if err := count("버린 더미", g.Discard); err != nil {
		return err
	}
	if total != OCDeckSize {
		return fmt.Errorf("카드 총수 = %d, want %d", total, OCDeckSize)
	}

	top := g.Top()
	if top == "" {
		return fmt.Errorf("버린 더미가 비었다")
	}
	if g.PendingDraw < 0 {
		return fmt.Errorf("pendingDraw = %d", g.PendingDraw)
	}
	if g.PendingDraw > 0 && ocAttackValue(top) == 0 {
		return fmt.Errorf("받을 카드 %d장인데 맨 위 %s 는 공격 카드가 아니다", g.PendingDraw, top)
	}
	switch {
	case ocIsJoker(top):
		if g.ActiveSuit != "" {
			return fmt.Errorf("맨 위가 조커인데 activeSuit = %q", g.ActiveSuit)
		}
	case ocRank(top) == ocRankSeven:
		if !ocValidSuit(g.ActiveSuit) {
			return fmt.Errorf("맨 위가 7 인데 activeSuit = %q", g.ActiveSuit)
		}
	default:
		if g.ActiveSuit != ocSuit(top) {
			return fmt.Errorf("맨 위 %s 인데 activeSuit = %q", top, g.ActiveSuit)
		}
	}
	if g.Direction != 1 && g.Direction != -1 {
		return fmt.Errorf("direction = %d", g.Direction)
	}
	for _, p := range g.Players {
		if p.Seat != g.CurrentSeat && len(g.Playable(p.Seat)) != 0 {
			return fmt.Errorf("차례가 아닌 seat%d 에게 playable 이 있다", p.Seat)
		}
	}
	return nil
}

// ocSnapshot 거부된 행동이 상태를 바꾸지 않았는지 비교하기 위한 요약
func ocSnapshot(g *OCGame) string {
	parts := []string{fmt.Sprintf("%s|cur=%d|dir=%d|suit=%s|pend=%d|turns=%d|seq=%d|deck=%v|disc=%v",
		g.Phase, g.CurrentSeat, g.Direction, g.ActiveSuit, g.PendingDraw, g.Turns, g.StateSeq,
		g.Deck, g.Discard)}
	for _, p := range g.Players {
		parts = append(parts, fmt.Sprintf("%v", p.Hand))
	}
	return strings.Join(parts, "|")
}

func ocEventKinds(evs []OCGameEvent) []string {
	kinds := []string{}
	for _, ev := range evs {
		kinds = append(kinds, ev.Kind)
	}
	return kinds
}

func ocHas(cards []OCCard, want OCCard) bool {
	for _, c := range cards {
		if c == want {
			return true
		}
	}
	return false
}

// TestOCCardEncoding 카드 코드·공격 값·정렬 순서
func TestOCCardEncoding(t *testing.T) {
	deck := ocFullDeck()
	if len(deck) != OCDeckSize || deck[0] != "S1" || deck[12] != "S13" || deck[13] != "H1" ||
		deck[51] != "C13" || deck[52] != "JB" || deck[53] != "JC" {
		t.Fatalf("덱 구성 이상: %v", deck)
	}
	values := map[OCCard]int{"S2": 2, "H2": 2, "D1": 3, "C1": 3, "JB": 5, "JC": 7, "S7": 0, "H13": 0, "C10": 0}
	for card, want := range values {
		if got := ocAttackValue(card); got != want {
			t.Fatalf("ocAttackValue(%s) = %d, want %d", card, got, want)
		}
	}
	if ocSuit("H10") != "H" || ocRank("H10") != 10 || ocSuit("JB") != "" || ocRank("JC") != 0 {
		t.Fatal("무늬·숫자 해석 이상")
	}
	for _, bad := range []OCCard{"", "X3", "S0", "S14", "Sx", "S"} {
		if ocRank(bad) != 0 {
			t.Fatalf("잘못된 코드 %q 의 숫자 = %d", bad, ocRank(bad))
		}
	}

	got := ocSortedCodes([]OCCard{"JC", "C3", "S13", "JB", "H1", "S2", "D10", "C1", "H12"})
	want := []string{"S2", "S13", "H1", "H12", "D10", "C1", "C3", "JB", "JC"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("정렬 = %v, want %v", got, want)
	}
	if empty := ocSortedCodes(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("빈 손패 정렬 = %#v, want []", empty)
	}

	labels := map[OCCard]string{"H7": "♥7", "S1": "♠A", "D11": "♦J", "C12": "♣Q", "S13": "♠K",
		"C10": "♣10", "JB": "흑백 조커", "JC": "컬러 조커"}
	for card, want := range labels {
		if got := ocCardLabel(card); got != want {
			t.Fatalf("ocCardLabel(%s) = %q, want %q", card, got, want)
		}
	}
}

// TestOCStart 인원별 시작 상태. 2~4인 7장, 5~6인 5장, 시작 카드는 조커가
// 아니고 효과를 적용하지 않는다. 카드 54장이 보존된다.
func TestOCStart(t *testing.T) {
	rng := ocRNG()
	for n := OCMinPlayers; n <= OCMaxPlayers; n++ {
		t.Run(fmt.Sprintf("%d인", n), func(t *testing.T) {
			wantHand := 7
			if n >= 5 {
				wantHand = 5
			}
			for round := 0; round < 200; round++ {
				g := ocNewStarted(t, n, rng)
				for _, p := range g.Players {
					if len(p.Hand) != wantHand {
						t.Fatalf("seat%d 손패 = %d, want %d", p.Seat, len(p.Hand), wantHand)
					}
				}
				if got, want := len(g.Deck), OCDeckSize-wantHand*n-1; got != want {
					t.Fatalf("덱 = %d, want %d", got, want)
				}
				top := g.Top()
				if len(g.Discard) != 1 || ocIsJoker(top) {
					t.Fatalf("시작 카드 = %v", g.Discard)
				}
				if g.ActiveSuit != ocSuit(top) || g.PendingDraw != 0 || g.Direction != 1 {
					t.Fatalf("시작 카드 %s 의 효과가 적용됐다: suit=%q pending=%d dir=%d",
						top, g.ActiveSuit, g.PendingDraw, g.Direction)
				}
				if g.Phase != OCPhaseTurn || g.CurrentSeat < 0 || g.CurrentSeat >= n {
					t.Fatalf("phase=%s current=%d", g.Phase, g.CurrentSeat)
				}
				if err := ocCheckInvariant(g); err != nil {
					t.Fatal(err)
				}
			}
		})
	}

	// 시작 인원 검증
	g := NewOCGame("solo")
	g.AddPlayer("혼자")
	if err := g.Start(rng); err == nil {
		t.Fatal("1인으로 시작됐다")
	}
	for i := 1; i < OCMaxPlayers; i++ {
		g.AddPlayer(fmt.Sprintf("P%d", i))
	}
	if _, err := g.AddPlayer("일곱째"); err == nil {
		t.Fatal("7번째 입장이 허용됐다")
	}
}

// TestOCStartJokerGoesUnder 뒤집은 카드가 조커면 덱 밑에 넣고 다시 뒤집는다
func TestOCStartJokerGoesUnder(t *testing.T) {
	sawJokerSkip := false
	for seed := int64(1); seed <= 400; seed++ {
		g := ocNewStarted(t, 2, rand.New(rand.NewSource(seed)))
		if ocIsJoker(g.Top()) {
			t.Fatalf("seed %d: 시작 카드가 조커다", seed)
		}
		if last := g.Deck[len(g.Deck)-1]; ocIsJoker(last) {
			sawJokerSkip = true
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	if !sawJokerSkip {
		t.Fatal("조커가 덱 밑으로 간 경우가 한 번도 나오지 않았다")
	}
}

// TestOCPlayableNormal 받을 카드가 없을 때. 무늬 일치·숫자 일치만 낼 수 있고,
// 조커는 언제나, 조커 위(activeSuit "")에는 아무 카드나 낼 수 있다.
func TestOCPlayableNormal(t *testing.T) {
	cases := []struct {
		name       string
		card, top  OCCard
		activeSuit string
		want       bool
	}{
		{"무늬 일치", "H3", "H9", "H", true},
		{"숫자 일치", "S9", "H9", "H", true},
		{"무늬도 숫자도 다름", "S3", "H9", "H", false},
		{"공격 카드도 일치해야 낸다", "S2", "H9", "H", false},
		{"같은 무늬 공격 카드", "H1", "H9", "H", true},
		{"흑백 조커는 언제나", "JB", "H9", "H", true},
		{"컬러 조커는 언제나", "JC", "C4", "C", true},
		{"조커 위 아무 카드", "D5", "JB", "", true},
		{"조커 위 아무 카드 (컬러)", "C12", "JC", "", true},
		{"조커 위 조커", "JC", "JB", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ocCanPlay(tc.card, tc.top, tc.activeSuit, 0); got != tc.want {
				t.Fatalf("ocCanPlay(%s on %s, suit=%q) = %v, want %v",
					tc.card, tc.top, tc.activeSuit, got, tc.want)
			}
		})
	}

	// 게임을 거쳐도 같은 판정이다
	g := ocRigged(t, [][]OCCard{{"H3", "S9", "S3", "JB"}, {"D4"}}, "H9")
	got := ocSortedCodes(g.Playable(0))
	if want := []string{"S9", "H3", "JB"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("playable = %v, want %v", got, want)
	}
	if err := g.Play(0, "S3", ""); err == nil {
		t.Fatal("무늬도 숫자도 다른 카드가 나갔다")
	}
	if err := g.Play(0, "S9", ""); err != nil {
		t.Fatalf("숫자 일치 카드 거부: %v", err)
	}
	if g.ActiveSuit != "S" || g.Top() != "S9" || g.CurrentSeat != 1 {
		t.Fatalf("낸 뒤 suit=%q top=%s current=%d", g.ActiveSuit, g.Top(), g.CurrentSeat)
	}
}

// TestOCDefenseTable 받을 카드가 있을 때의 방어 규칙 표. 표의 네 줄을 각각
// 54장 전부에 대해 검사한다.
func TestOCDefenseTable(t *testing.T) {
	rows := []struct {
		name string
		top  OCCard
		want []OCCard
	}{
		{"맨 위 2: 다른 2, 같은 무늬의 A, 조커 둘", "H2",
			[]OCCard{"S2", "D2", "C2", "H1", "JB", "JC"}},
		{"맨 위 A: 다른 A, 조커 둘", "H1",
			[]OCCard{"S1", "D1", "C1", "JB", "JC"}},
		{"맨 위 흑백 조커: 컬러 조커", "JB",
			[]OCCard{"JC"}},
		{"맨 위 컬러 조커: 없음", "JC",
			[]OCCard{}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			hand := []OCCard{}
			for _, c := range ocFullDeck() {
				if c != row.top {
					hand = append(hand, c)
				}
			}
			activeSuit := ocSuit(row.top)
			got := ocSortedCodes(ocPlayable(hand, row.top, activeSuit, ocAttackValue(row.top)))
			want := ocSortedCodes(row.want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("방어 카드 = %v, want %v", got, want)
			}

			// 게임을 거쳐도 같다: 방어 카드가 아닌 것은 거부되고 상태가 그대로다
			g := ocRigged(t, [][]OCCard{{"S5"}, {"H5", "D9", "S13", "C7"}}, row.top)
			g.PendingDraw = ocAttackValue(row.top)
			g.ActiveSuit = activeSuit
			before := ocSnapshot(g)
			if err := g.Play(0, "S5", ""); err == nil {
				t.Fatal("받을 카드가 있는데 일반 카드가 나갔다")
			}
			if ocSnapshot(g) != before {
				t.Fatal("거부된 행동이 상태를 바꿨다")
			}
		})
	}

	// 맨 위 2 위에 다른 무늬의 A 는 낼 수 없다 (무늬도 숫자도 다르다)
	if ocCanPlay("S1", "H2", "H", 2) {
		t.Fatal("다른 무늬의 A 로 2 를 막았다")
	}
	// 맨 위 A 위에 같은 무늬의 2 는 값이 낮아 낼 수 없다
	if ocCanPlay("H2", "H1", "H", 3) {
		t.Fatal("값이 낮은 2 로 A 를 막았다")
	}
}

// TestOCSevenSuitChoice 7 은 무늬를 골라야 낼 수 있고(없으면 거부), 그 뒤의
// 일치 판정은 고른 무늬를 따른다. 같은 무늬를 고를 수도 있다.
func TestOCSevenSuitChoice(t *testing.T) {
	g := ocRigged(t, [][]OCCard{{"H7", "H4"}, {"H9", "S9", "D7", "C3"}, {"C5"}}, "H10")

	before := ocSnapshot(g)
	for _, bad := range []string{"", "X", "s", "JB"} {
		if err := g.Play(0, "H7", bad); err == nil {
			t.Fatalf("무늬 %q 로 7 이 나갔다", bad)
		}
		if ocSnapshot(g) != before {
			t.Fatalf("무늬 %q 거부가 상태를 바꿨다", bad)
		}
	}

	if err := g.Play(0, "H7", "S"); err != nil {
		t.Fatalf("7 내기: %v", err)
	}
	if g.ActiveSuit != "S" || g.Top() != "H7" || g.CurrentSeat != 1 {
		t.Fatalf("7 뒤 suit=%q top=%s current=%d", g.ActiveSuit, g.Top(), g.CurrentSeat)
	}
	if la := g.LastAction; la == nil || la.Kind != OCActionPlay || la.Card != "H7" || la.Suit != "S" {
		t.Fatalf("lastAction = %+v", g.LastAction)
	}
	kinds := ocEventKinds(g.DrainEvents())
	if want := []string{"played", "suit_changed", "one_card"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("이벤트 = %v, want %v", kinds, want)
	}

	// 고른 무늬(스페이드)와 숫자 7 만 낼 수 있다. 7 의 원래 무늬(하트)는 안 된다.
	got := ocSortedCodes(g.Playable(1))
	if want := []string{"S9", "D7"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("7 뒤 playable = %v, want %v", got, want)
	}
	if err := g.Play(1, "H9", ""); err == nil {
		t.Fatal("7 의 원래 무늬 카드가 나갔다")
	}
	if err := g.Play(1, "S9", ""); err != nil {
		t.Fatalf("고른 무늬 카드 거부: %v", err)
	}
	if g.ActiveSuit != "S" {
		t.Fatalf("activeSuit = %q", g.ActiveSuit)
	}

	// 같은 무늬를 골라도 된다. 7 이 아닌 카드의 suit 값은 무시된다.
	g2 := ocRigged(t, [][]OCCard{{"D7", "D3", "S8"}, {"C9"}}, "D10")
	if err := g2.Play(0, "D7", "D"); err != nil {
		t.Fatalf("같은 무늬 고르기: %v", err)
	}
	if g2.ActiveSuit != "D" {
		t.Fatalf("activeSuit = %q", g2.ActiveSuit)
	}
	g3 := ocRigged(t, [][]OCCard{{"D3", "S8"}, {"C9"}}, "D10")
	if err := g3.Play(0, "D3", "S"); err != nil {
		t.Fatalf("일반 카드: %v", err)
	}
	if g3.ActiveSuit != "D" || g3.LastAction.Suit != "" {
		t.Fatalf("일반 카드의 suit 가 반영됐다: %q %+v", g3.ActiveSuit, g3.LastAction)
	}
}

// TestOCAttackAccumulationAndDefense 공격이 방어로 이어지며 쌓이고, 막지
// 못한 사람이 전부 받는다. 받은 뒤 받을 카드는 0 이고 차례가 끝난다.
func TestOCAttackAccumulationAndDefense(t *testing.T) {
	g := ocRigged(t, [][]OCCard{
		{"S2", "S9", "D4"},
		{"S1", "H5", "C6"},
		{"JB", "H6", "C8"},
		{"JC", "H8", "C9"},
	}, "S5")
	rng := ocRNG()

	steps := []struct {
		seat    int
		card    OCCard
		pending int
	}{
		{0, "S2", 2},  // 2장
		{1, "S1", 5},  // 같은 무늬의 A 로 방어 (+3)
		{2, "JB", 10}, // 흑백 조커 (+5)
		{3, "JC", 17}, // 컬러 조커 (+7)
	}
	for _, st := range steps {
		if g.CurrentSeat != st.seat {
			t.Fatalf("%s 차례 = seat%d, want seat%d", st.card, g.CurrentSeat, st.seat)
		}
		if err := g.Play(st.seat, st.card, ""); err != nil {
			t.Fatalf("Play %s: %v", st.card, err)
		}
		if g.PendingDraw != st.pending {
			t.Fatalf("%s 뒤 pendingDraw = %d, want %d", st.card, g.PendingDraw, st.pending)
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}
	}

	// seat0 은 컬러 조커를 막을 카드가 없다
	if g.CurrentSeat != 0 || len(g.Playable(0)) != 0 {
		t.Fatalf("current=%d playable=%v", g.CurrentSeat, g.Playable(0))
	}
	if err := g.Play(0, "S9", ""); err == nil {
		t.Fatal("받을 카드가 있는데 일반 카드가 나갔다")
	}
	g.DrainEvents()
	if err := g.Draw(0, rng); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if got := len(g.Players[0].Hand); got != 2+17 {
		t.Fatalf("벌칙 뒤 손패 = %d, want 19", got)
	}
	if g.PendingDraw != 0 || g.CurrentSeat != 1 {
		t.Fatalf("벌칙 뒤 pending=%d current=%d", g.PendingDraw, g.CurrentSeat)
	}
	if la := g.LastAction; la.Kind != OCActionPenalty || la.Count != 17 || la.Seat != 0 {
		t.Fatalf("lastAction = %+v", la)
	}
	evs := g.DrainEvents()
	if len(evs) != 1 || evs[0].Kind != "penalty" || evs[0].Message != "P0님이 17장을 받았습니다" {
		t.Fatalf("벌칙 이벤트 = %+v", evs)
	}
	// 맨 위가 조커이고 받을 카드가 없으니 아무 카드나 낼 수 있다
	if g.ActiveSuit != "" {
		t.Fatalf("activeSuit = %q, want \"\"", g.ActiveSuit)
	}
	if got := ocSortedCodes(g.Playable(1)); !reflect.DeepEqual(got, []string{"H5", "C6"}) {
		t.Fatalf("조커 위 playable = %v", got)
	}
	if err := ocCheckInvariant(g); err != nil {
		t.Fatal(err)
	}
}

// TestOCActiveSuitAfterPenalty 벌칙을 받은 뒤의 activeSuit. 맨 위가 조커면 "",
// 아니면 맨 위 카드의 무늬 (7 이었으면 고른 무늬 유지).
func TestOCActiveSuitAfterPenalty(t *testing.T) {
	rng := ocRNG()

	t.Run("일반 공격 카드", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"D2", "C4"}, {"S5", "D9"}, {"H3"}}, "D8")
		if err := g.Play(0, "D2", ""); err != nil {
			t.Fatal(err)
		}
		if err := g.Draw(1, rng); err != nil {
			t.Fatal(err)
		}
		if g.ActiveSuit != "D" || g.PendingDraw != 0 || len(g.Players[1].Hand) != 4 {
			t.Fatalf("suit=%q pending=%d hand=%d", g.ActiveSuit, g.PendingDraw, len(g.Players[1].Hand))
		}
	})

	t.Run("조커", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"JB", "C4"}, {"S5", "D9"}, {"H3"}}, "D8")
		if err := g.Play(0, "JB", ""); err != nil {
			t.Fatal(err)
		}
		if g.PendingDraw != 5 {
			t.Fatalf("pending = %d", g.PendingDraw)
		}
		if err := g.Draw(1, rng); err != nil {
			t.Fatal(err)
		}
		if g.ActiveSuit != "" || len(g.Players[1].Hand) != 7 {
			t.Fatalf("suit=%q hand=%d", g.ActiveSuit, len(g.Players[1].Hand))
		}
		// 다음 사람은 아무 카드나 낼 수 있다
		if err := g.Play(2, "H3", ""); err != nil {
			t.Fatalf("조커 위 아무 카드: %v", err)
		}
	})

	t.Run("7 이었으면 고른 무늬 유지", func(t *testing.T) {
		// 규칙상 받을 카드가 있을 때 맨 위는 늘 공격 카드지만, 고른 무늬가
		// 벌칙으로 지워지지 않는다는 것을 상태를 직접 만들어 확인한다
		g := ocRigged(t, [][]OCCard{{"C4"}, {"S5"}}, "H7")
		g.ActiveSuit = "S"
		g.PendingDraw = 2
		if err := g.Draw(0, rng); err != nil {
			t.Fatal(err)
		}
		if g.ActiveSuit != "S" || g.PendingDraw != 0 {
			t.Fatalf("suit=%q pending=%d", g.ActiveSuit, g.PendingDraw)
		}
	})
}

// TestOCTurnMovement J·Q·K 의 차례 이동. 3인 이상과 2인을 각각 확인한다.
func TestOCTurnMovement(t *testing.T) {
	cases := []struct {
		name      string
		players   int
		card      OCCard
		wantSeat  int
		wantDir   int
		wantKinds []string
		skipped   int // skipped 이벤트의 좌석 (-1 없음)
	}{
		{"4인 J: 다음 한 사람을 건너뛴다", 4, "S11", 2, 1, []string{"played", "skipped"}, 1},
		{"4인 Q: 방향 반대", 4, "S12", 3, -1, []string{"played", "reversed"}, -1},
		{"4인 K: 한 번 더", 4, "S13", 0, 1, []string{"played", "again"}, -1},
		{"4인 일반 카드: 다음 사람", 4, "S9", 1, 1, []string{"played"}, -1},
		{"3인 J", 3, "S11", 2, 1, []string{"played", "skipped"}, 1},
		{"3인 Q", 3, "S12", 2, -1, []string{"played", "reversed"}, -1},
		{"2인 J: 낸 사람이 한 번 더", 2, "S11", 0, 1, []string{"played", "skipped"}, 1},
		{"2인 Q: 낸 사람이 한 번 더", 2, "S12", 0, -1, []string{"played", "reversed"}, -1},
		{"2인 K: 한 번 더", 2, "S13", 0, 1, []string{"played", "again"}, -1},
		{"2인 일반 카드: 상대", 2, "S9", 1, 1, []string{"played"}, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hands := [][]OCCard{{tc.card, "H3", "D4"}}
			fillers := []OCCard{"C3", "C4", "C5", "C6", "C8"}
			for i := 1; i < tc.players; i++ {
				hands = append(hands, []OCCard{fillers[i-1]})
			}
			g := ocRigged(t, hands, "S5")
			seqBefore := g.StateSeq
			if err := g.Play(0, tc.card, ""); err != nil {
				t.Fatalf("Play: %v", err)
			}
			if g.CurrentSeat != tc.wantSeat || g.Direction != tc.wantDir {
				t.Fatalf("current=%d dir=%d, want %d/%d", g.CurrentSeat, g.Direction, tc.wantSeat, tc.wantDir)
			}
			if g.StateSeq == seqBefore {
				t.Fatal("차례가 새로 열렸는데 StateSeq 가 그대로다 (마감이 다시 걸리지 않는다)")
			}
			if g.PendingDraw != 0 || g.Turns != 1 {
				t.Fatalf("pending=%d turns=%d", g.PendingDraw, g.Turns)
			}
			evs := g.DrainEvents()
			if kinds := ocEventKinds(evs); !reflect.DeepEqual(kinds, tc.wantKinds) {
				t.Fatalf("이벤트 = %v, want %v", kinds, tc.wantKinds)
			}
			if tc.skipped >= 0 && evs[1].Seat != tc.skipped {
				t.Fatalf("건너뛴 좌석 = %d, want %d", evs[1].Seat, tc.skipped)
			}
			if err := ocCheckInvariant(g); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestOCReverseThenNextSeat 방향이 반대로 바뀐 뒤에는 좌석 번호가 줄어드는
// 쪽으로 차례가 돈다. J 의 건너뛰기와 공격도 바뀐 방향을 따른다.
func TestOCReverseThenNextSeat(t *testing.T) {
	g := ocRigged(t, [][]OCCard{
		{"S12", "H3", "D4"},
		{"C3", "C4"},
		{"S11", "C5", "C6"},
		{"S9", "S2", "C8"},
	}, "S5")
	rng := ocRNG()

	if err := g.Play(0, "S12", ""); err != nil { // Q: 0 → 3
		t.Fatal(err)
	}
	if g.CurrentSeat != 3 || g.Direction != -1 || g.NextSeat(3) != 2 {
		t.Fatalf("Q 뒤 current=%d dir=%d next=%d", g.CurrentSeat, g.Direction, g.NextSeat(3))
	}
	if err := g.Play(3, "S9", ""); err != nil { // 일반: 3 → 2
		t.Fatal(err)
	}
	if g.CurrentSeat != 2 {
		t.Fatalf("반대 방향 다음 좌석 = %d, want 2", g.CurrentSeat)
	}
	if err := g.Play(2, "S11", ""); err != nil { // J: 1 을 건너뛰고 2 → 0
		t.Fatal(err)
	}
	if g.CurrentSeat != 0 {
		t.Fatalf("반대 방향 J 뒤 좌석 = %d, want 0", g.CurrentSeat)
	}
	if err := g.Draw(0, rng); err != nil { // 받기: 0 → 3 (좌석 번호가 돌아간다)
		t.Fatal(err)
	}
	if g.CurrentSeat != 3 {
		t.Fatalf("0 다음 좌석 = %d, want 3", g.CurrentSeat)
	}
	if err := g.Play(3, "S2", ""); err != nil { // 공격: 3 → 2 가 받는다
		t.Fatal(err)
	}
	if g.CurrentSeat != 2 || g.PendingDraw != 2 {
		t.Fatalf("공격 뒤 current=%d pending=%d", g.CurrentSeat, g.PendingDraw)
	}

	// Q 를 한 번 더 내면 다시 시계 방향
	g2 := ocRigged(t, [][]OCCard{{"S12", "H3"}, {"C3", "C4"}, {"C5", "C6"}, {"H12", "C8"}}, "S5")
	g2.Play(0, "S12", "")
	if err := g2.Play(3, "H12", ""); err != nil {
		t.Fatal(err)
	}
	if g2.Direction != 1 || g2.CurrentSeat != 0 {
		t.Fatalf("Q 두 번 뒤 dir=%d current=%d", g2.Direction, g2.CurrentSeat)
	}
}

// TestOCReshuffle 덱이 떨어지면 버린 더미에서 맨 위 카드만 남기고 섞어 덱으로
// 만든다. 맨 위 카드는 그대로이고 카드 총수 54가 보존된다.
func TestOCReshuffle(t *testing.T) {
	rng := ocRNG()

	t.Run("받다가 덱이 떨어지면 다시 섞는다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S3", "S4"}, {"H3", "H4"}}, "D9")
		// 덱 2장만 남기고 나머지를 버린 더미 밑으로 옮긴다
		moved := append([]OCCard{}, g.Deck[2:]...)
		g.Deck = append([]OCCard{}, g.Deck[:2]...)
		g.Discard = append(moved, "D9")
		g.PendingDraw = 0
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}

		// 1장씩 두 번 받으면 덱이 0 이 된다 (아직 섞지 않는다)
		g.Draw(0, rng)
		g.Draw(1, rng)
		if len(g.Deck) != 0 || len(g.Discard) != len(moved)+1 {
			t.Fatalf("deck=%d discard=%d", len(g.Deck), len(g.Discard))
		}
		g.DrainEvents()

		// 다음 받기에서 섞는다
		if err := g.Draw(0, rng); err != nil {
			t.Fatal(err)
		}
		if g.Top() != "D9" || len(g.Discard) != 1 {
			t.Fatalf("섞은 뒤 버린 더미 = %v", g.Discard)
		}
		if got, want := len(g.Deck), len(moved)-1; got != want {
			t.Fatalf("섞은 뒤 덱 = %d, want %d", got, want)
		}
		if g.ActiveSuit != "D" {
			t.Fatalf("activeSuit = %q", g.ActiveSuit)
		}
		kinds := ocEventKinds(g.DrainEvents())
		if want := []string{"reshuffled", "drew"}; !reflect.DeepEqual(kinds, want) {
			t.Fatalf("이벤트 = %v, want %v", kinds, want)
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("벌칙 도중에 섞고 이어서 받는다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S3"}, {"H3"}}, "JC")
		moved := append([]OCCard{}, g.Deck[3:]...)
		g.Deck = append([]OCCard{}, g.Deck[:3]...)
		g.Discard = append(moved, "JC")
		g.ActiveSuit = ""
		g.PendingDraw = 7
		if err := g.Draw(0, rng); err != nil {
			t.Fatal(err)
		}
		if got := len(g.Players[0].Hand); got != 8 {
			t.Fatalf("손패 = %d, want 8", got)
		}
		if g.Top() != "JC" || len(g.Discard) != 1 || len(g.Deck) != len(moved)-4 {
			t.Fatalf("top=%s discard=%d deck=%d", g.Top(), len(g.Discard), len(g.Deck))
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("그래도 모자라면 있는 만큼만 받는다", func(t *testing.T) {
		// 카드 대부분이 손패에 있다: 덱 1장, 버린 더미는 맨 위 포함 3장
		all := ocFullDeck()
		hand0 := []OCCard{}
		hand1 := []OCCard{}
		for _, c := range all {
			switch c {
			case "S3", "S4", "S5", "JC":
			default:
				if len(hand0) < 25 {
					hand0 = append(hand0, c)
				} else {
					hand1 = append(hand1, c)
				}
			}
		}
		g := ocRigged(t, [][]OCCard{hand0, hand1}, "JC")
		g.Deck = []OCCard{"S3"}
		g.Discard = []OCCard{"S4", "S5", "JC"}
		g.ActiveSuit = ""
		g.PendingDraw = 7
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}

		if err := g.Draw(0, rng); err != nil {
			t.Fatal(err)
		}
		if got := len(g.Players[0].Hand); got != 25+3 {
			t.Fatalf("손패 = %d, want 28 (3장만 받는다)", got)
		}
		if g.LastAction.Count != 3 || g.PendingDraw != 0 || g.CurrentSeat != 1 {
			t.Fatalf("count=%d pending=%d current=%d", g.LastAction.Count, g.PendingDraw, g.CurrentSeat)
		}
		if len(g.Deck) != 0 || len(g.Discard) != 1 || g.Top() != "JC" {
			t.Fatalf("deck=%d discard=%v", len(g.Deck), g.Discard)
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatal(err)
		}

		// 받을 카드가 하나도 없어도 차례는 넘어간다
		g.DrainEvents()
		if err := g.Draw(1, rng); err != nil {
			t.Fatal(err)
		}
		if g.CurrentSeat != 0 || g.LastAction.Count != 0 {
			t.Fatalf("current=%d count=%d", g.CurrentSeat, g.LastAction.Count)
		}
		evs := g.DrainEvents()
		if len(evs) != 1 || evs[0].Kind != "drew" || !strings.Contains(evs[0].Message, "받을 카드가 없어") {
			t.Fatalf("이벤트 = %+v", evs)
		}
	})
}

// TestOCLastCardWins 손패가 0장이 되면 즉시 종료. 마지막 카드가 공격·특수여도
// 효과 없이 승리다. 순위는 남은 장수 오름차순, 같으면 좌석 순.
func TestOCLastCardWins(t *testing.T) {
	cases := []struct {
		name string
		card OCCard
		suit string
	}{
		{"일반 카드", "S9", ""},
		{"공격 카드 2", "S2", ""},
		{"공격 카드 A", "S1", ""},
		{"흑백 조커", "JB", ""},
		{"컬러 조커", "JC", ""},
		{"J 점프", "S11", ""},
		{"Q 방향 반대", "S12", ""},
		{"K 한 번 더", "S13", ""},
		{"7 무늬 바꾸기", "S7", "H"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := ocRigged(t, [][]OCCard{
				{tc.card},
				{"H3", "H4", "H5"},
				{"D3"},
				{"C3", "C4", "C5"},
			}, "S5")
			if err := g.Play(0, tc.card, tc.suit); err != nil {
				t.Fatalf("Play: %v", err)
			}
			if g.Phase != OCPhaseGameOver || g.WinnerSeat != 0 {
				t.Fatalf("phase=%s winner=%d", g.Phase, g.WinnerSeat)
			}
			if g.PendingDraw != 0 {
				t.Fatalf("마지막 카드의 공격이 적용됐다: pending=%d", g.PendingDraw)
			}
			if kinds := ocEventKinds(g.DrainEvents()); !reflect.DeepEqual(kinds, []string{"played"}) {
				t.Fatalf("이벤트 = %v, want [played]", kinds)
			}
			if len(g.Playable(0)) != 0 || len(g.Playable(1)) != 0 {
				t.Fatal("종료 뒤에 playable 이 남았다")
			}

			ranking := g.Ranking()
			order := []int{}
			for _, r := range ranking {
				order = append(order, r.Seat)
			}
			if want := []int{0, 2, 1, 3}; !reflect.DeepEqual(order, want) {
				t.Fatalf("순위 = %v, want %v", order, want)
			}
			if ranking[0].HandCount != 0 || ranking[0].Hand == nil || len(ranking[0].Hand) != 0 {
				t.Fatalf("승자 손패 = %#v", ranking[0])
			}
			if !reflect.DeepEqual(ranking[2].Hand, []string{"H3", "H4", "H5"}) || ranking[2].HandCount != 3 {
				t.Fatalf("남은 손패 공개 = %+v", ranking[2])
			}

			// 종료 뒤의 행동은 전부 거부된다
			before := ocSnapshot(g)
			if err := g.Play(1, "H3", ""); err == nil {
				t.Fatal("종료 뒤 카드 내기가 허용됐다")
			}
			if err := g.Draw(1, ocRNG()); err == nil {
				t.Fatal("종료 뒤 카드 받기가 허용됐다")
			}
			g.AutoDraw(ocRNG())
			if ocSnapshot(g) != before {
				t.Fatal("종료 뒤 행동이 상태를 바꿨다")
			}
		})
	}
}

// TestOCRejects 내 차례가 아닐 때·손패에 없는 카드·낼 수 없는 카드는 거부되고
// 상태가 바뀌지 않는다.
func TestOCRejects(t *testing.T) {
	g := ocRigged(t, [][]OCCard{{"S9", "H3"}, {"S10", "D4"}, {"C5"}}, "S5")
	rng := ocRNG()
	before := ocSnapshot(g)

	cases := []struct {
		name string
		do   func() error
		want string
	}{
		{"내 차례가 아닐 때 내기", func() error { return g.Play(1, "S10", "") }, "차례"},
		{"내 차례가 아닐 때 받기", func() error { return g.Draw(1, rng) }, "차례"},
		{"없는 좌석", func() error { return g.Play(7, "S10", "") }, "차례"},
		{"음수 좌석 (관전자)", func() error { return g.Draw(-1, rng) }, "차례"},
		{"손패에 없는 카드", func() error { return g.Play(0, "S10", "") }, "손패에 없는"},
		{"잘못된 카드 코드", func() error { return g.Play(0, "ZZ", "") }, "손패에 없는"},
		{"빈 카드 코드", func() error { return g.Play(0, "", "") }, "손패에 없는"},
		{"낼 수 없는 카드", func() error { return g.Play(0, "H3", "") }, "낼 수 없는"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.do()
			if err == nil {
				t.Fatal("거부되지 않았다")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("문구 = %q, want %q 포함", err.Error(), tc.want)
			}
			if strings.ContainsAny(err.Error(), "!—–") {
				t.Fatalf("문구에 느낌표·줄표: %q", err.Error())
			}
			if ocSnapshot(g) != before {
				t.Fatal("거부된 행동이 상태를 바꿨다")
			}
		})
	}
	if len(g.DrainEvents()) != 0 {
		t.Fatal("거부된 행동이 이벤트를 남겼다")
	}

	// 시작 전에는 아무것도 할 수 없다
	w := NewOCGame("w")
	w.AddPlayer("가")
	w.AddPlayer("나")
	if err := w.Play(0, "S1", ""); err == nil {
		t.Fatal("시작 전 카드 내기가 허용됐다")
	}
	if err := w.Draw(0, rng); err == nil {
		t.Fatal("시작 전 카드 받기가 허용됐다")
	}
}

// TestOCDraw 받을 카드가 없을 때는 낼 카드가 있어도 받기를 고를 수 있다.
// 1장을 받고 차례가 끝난다 (받은 카드를 바로 낼 수 없다).
func TestOCDraw(t *testing.T) {
	g := ocRigged(t, [][]OCCard{{"S9", "H3"}, {"S10", "D4"}}, "S5")
	rng := ocRNG()
	if len(g.Playable(0)) == 0 {
		t.Fatal("테스트 준비 오류: 낼 카드가 있어야 한다")
	}
	deckTop := g.Deck[0]
	if err := g.Draw(0, rng); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if len(g.Players[0].Hand) != 3 || !ocHas(g.Players[0].Hand, deckTop) {
		t.Fatalf("손패 = %v", g.Players[0].Hand)
	}
	if g.CurrentSeat != 1 || g.Turns != 1 {
		t.Fatalf("current=%d turns=%d", g.CurrentSeat, g.Turns)
	}
	if la := g.LastAction; la.Kind != OCActionDraw || la.Count != 1 || la.Card != "" {
		t.Fatalf("lastAction = %+v", la)
	}
	evs := g.DrainEvents()
	if len(evs) != 1 || evs[0].Kind != "drew" || evs[0].Message != "P0님이 1장을 받았습니다" {
		t.Fatalf("이벤트 = %+v", evs)
	}
	// 받은 직후에는 차례가 넘어가 그 카드를 낼 수 없다
	if err := g.Play(0, deckTop, "S"); err == nil {
		t.Fatal("받은 카드를 바로 냈다")
	}
}

// TestOCAutoDraw 차례 제한 시간이 지나면 oc_draw 와 같은 처리를 한다.
// 받을 카드가 쌓여 있으면 전부 받는다.
func TestOCAutoDraw(t *testing.T) {
	rng := ocRNG()

	g := ocRigged(t, [][]OCCard{{"S9", "H3"}, {"S10", "D4"}, {"C5"}}, "S5")
	g.AutoDraw(rng)
	if len(g.Players[0].Hand) != 3 || g.CurrentSeat != 1 || g.LastAction.Kind != OCActionDraw {
		t.Fatalf("자동 받기: hand=%d current=%d last=%+v", len(g.Players[0].Hand), g.CurrentSeat, g.LastAction)
	}
	if kinds := ocEventKinds(g.DrainEvents()); !reflect.DeepEqual(kinds, []string{"drew"}) {
		t.Fatalf("이벤트 = %v", kinds)
	}

	// 받을 카드가 쌓인 채 시간이 지나면 막을 카드가 있어도 전부 받는다
	g2 := ocRigged(t, [][]OCCard{{"S2", "H3"}, {"H2", "D4"}, {"C5"}}, "S5")
	if err := g2.Play(0, "S2", ""); err != nil {
		t.Fatal(err)
	}
	g2.DrainEvents()
	g2.AutoDraw(rng)
	if len(g2.Players[1].Hand) != 4 || g2.PendingDraw != 0 || g2.CurrentSeat != 2 {
		t.Fatalf("자동 벌칙: hand=%d pending=%d current=%d",
			len(g2.Players[1].Hand), g2.PendingDraw, g2.CurrentSeat)
	}
	if la := g2.LastAction; la.Kind != OCActionPenalty || la.Count != 2 || la.Seat != 1 {
		t.Fatalf("lastAction = %+v", la)
	}
	if g2.ActiveSuit != "S" {
		t.Fatalf("activeSuit = %q", g2.ActiveSuit)
	}
	if err := ocCheckInvariant(g2); err != nil {
		t.Fatal(err)
	}
}

// TestOCEventsAndMessages 한 행동의 이벤트 순서(played → 효과 → one_card)와
// 문구. 조사는 받침에 맞고 느낌표·줄표가 없다.
func TestOCEventsAndMessages(t *testing.T) {
	g := ocRigged(t, [][]OCCard{{"S11", "H3"}, {"C3", "C4"}, {"C5", "C6"}}, "S5")
	g.Players[0].Name = "보리"
	g.Players[1].Name = "연습봇1"
	if err := g.Play(0, "S11", ""); err != nil {
		t.Fatal(err)
	}
	evs := g.DrainEvents()
	if kinds := ocEventKinds(evs); !reflect.DeepEqual(kinds, []string{"played", "skipped", "one_card"}) {
		t.Fatalf("이벤트 = %v", kinds)
	}
	wantMsgs := []string{"보리님이 ♠J를 냈습니다", "연습봇1님의 차례를 건너뜁니다", "보리님 원카드"}
	for i, want := range wantMsgs {
		if evs[i].Message != want {
			t.Fatalf("이벤트 %d 문구 = %q, want %q", i, evs[i].Message, want)
		}
	}
	if evs[0].Seat != 0 || evs[1].Seat != 1 || evs[2].Seat != 0 {
		t.Fatalf("이벤트 좌석 = %d %d %d", evs[0].Seat, evs[1].Seat, evs[2].Seat)
	}

	msgs := map[string]struct {
		hand []OCCard
		top  OCCard
		card OCCard
		suit string
		want string
	}{
		"7 받침 을":  {[]OCCard{"H7", "C9", "C10"}, "H5", "H7", "S", "보리님이 ♥7을 냈습니다. 무늬는 스페이드입니다"},
		"2 받침 없음": {[]OCCard{"H2", "C9", "C10"}, "H5", "H2", "", "보리님이 ♥2를 냈습니다. 받을 카드는 2장입니다"},
		"10 받침 을": {[]OCCard{"H10", "C9", "C8"}, "H5", "H10", "", "보리님이 ♥10을 냈습니다"},
		"A 받침 없음": {[]OCCard{"D1", "C9", "C10"}, "D5", "D1", "", "보리님이 ♦A를 냈습니다. 받을 카드는 3장입니다"},
		"조커":      {[]OCCard{"JB", "C9", "C10"}, "D5", "JB", "", "보리님이 흑백 조커를 냈습니다. 받을 카드는 5장입니다"},
	}
	for name, m := range msgs {
		t.Run(name, func(t *testing.T) {
			g := ocRigged(t, [][]OCCard{m.hand, {"S3"}}, m.top)
			g.Players[0].Name = "보리"
			if err := g.Play(0, m.card, m.suit); err != nil {
				t.Fatal(err)
			}
			evs := g.DrainEvents()
			if evs[0].Kind != "played" || evs[0].Message != m.want {
				t.Fatalf("문구 = %q, want %q", evs[0].Message, m.want)
			}
			for _, ev := range evs {
				if strings.ContainsAny(ev.Message, "!—–") || strings.Contains(ev.Message, "(를)") ||
					strings.Contains(ev.Message, "(으)") {
					t.Fatalf("문구 규칙 위반: %q", ev.Message)
				}
			}
		})
	}

	// 7 의 무늬 바꾸기 이벤트는 받침에 맞는 조사를 쓴다
	for suit, want := range map[string]string{
		"S": "무늬가 스페이드로 바뀌었습니다", "H": "무늬가 하트로 바뀌었습니다",
		"D": "무늬가 다이아로 바뀌었습니다", "C": "무늬가 클로버로 바뀌었습니다",
	} {
		g := ocRigged(t, [][]OCCard{{"H7", "C9", "C10"}, {"S3"}}, "H5")
		if err := g.Play(0, "H7", suit); err != nil {
			t.Fatal(err)
		}
		evs := g.DrainEvents()
		if len(evs) != 2 || evs[1].Kind != "suit_changed" || evs[1].Message != want {
			t.Fatalf("무늬 %s 이벤트 = %+v", suit, evs)
		}
	}
}

// ==================== 봇 판단 ====================

// ocSimState seat 시점에서 봇이 받는 입력. 허브의 buildOCState 가 싣는 것과
// 같은 정보(자기 손패와 공개 정보)만 담는다.
func ocSimState(g *OCGame, seat int) ocBotState {
	players := []ocBotPlayerView{}
	for _, p := range g.Players {
		players = append(players, ocBotPlayerView{Seat: p.Seat, HandCount: len(p.Hand)})
	}
	return ocBotState{
		YourSeat:    seat,
		Phase:       g.Phase,
		CurrentSeat: g.CurrentSeat,
		Direction:   g.Direction,
		DeckLeft:    len(g.Deck),
		Top:         string(g.Top()),
		ActiveSuit:  g.ActiveSuit,
		PendingDraw: g.PendingDraw,
		YourHand:    ocSortedCodes(g.Players[seat].Hand),
		Players:     players,
	}
}

// TestOCBotChoices 봇 판단의 고정 사례
func TestOCBotChoices(t *testing.T) {
	rng := ocRNG()
	choose := func(g *OCGame) ocBotMove { return ocBotChoose(ocSimState(g, 0), rng) }

	t.Run("방어할 수 있으면 방어하고 조커는 아낀다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S2", "H1", "JB", "JC", "D9"}, {"C3", "C4", "C5"}}, "H2")
		g.PendingDraw = 2
		if m := choose(g); !m.Play || m.Card != "S2" {
			t.Fatalf("수 = %+v, want S2", m)
		}
		g.Players[0].Hand = []OCCard{"JB", "JC", "D9"}
		if m := choose(g); !m.Play || m.Card != "JB" {
			t.Fatalf("수 = %+v, want JB", m)
		}
	})

	t.Run("막을 카드가 없으면 받는다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S2", "H1", "JB", "D9"}, {"C3", "C4", "C5"}}, "JC")
		g.ActiveSuit = ""
		g.PendingDraw = 7
		if m := choose(g); m.Play {
			t.Fatalf("수 = %+v, want 받기", m)
		}
	})

	t.Run("낼 수 있으면 뽑지 않는다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S9", "H3", "D4"}, {"C3", "C4", "C5"}}, "S5")
		if m := choose(g); !m.Play || m.Card != "S9" {
			t.Fatalf("수 = %+v, want S9", m)
		}
	})

	t.Run("7 과 조커는 낼 게 없을 때를 위해 아낀다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S7", "JB", "S9", "H3"}, {"C3", "C4", "C5"}}, "S5")
		if m := choose(g); !m.Play || m.Card != "S9" {
			t.Fatalf("수 = %+v, want S9", m)
		}
		// 일반 카드가 없으면 7 을 먼저, 그다음 조커
		g.Players[0].Hand = []OCCard{"S7", "JB", "H3", "H4", "D6"}
		if m := choose(g); !m.Play || m.Card != "S7" || m.Suit != "H" {
			t.Fatalf("수 = %+v, want S7 (무늬 H)", m)
		}
		g.Players[0].Hand = []OCCard{"JB", "JC", "H3", "D6"}
		if m := choose(g); !m.Play || m.Card != "JB" {
			t.Fatalf("수 = %+v, want JB", m)
		}
	})

	t.Run("7 의 무늬는 손패에 가장 많은 무늬", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S7", "D3", "D4", "D9", "C6", "JB"}, {"C3", "C4", "C5"}}, "S5")
		if m := choose(g); !m.Play || m.Card != "S7" || m.Suit != "D" {
			t.Fatalf("수 = %+v, want S7 (무늬 D)", m)
		}
	})

	t.Run("다음 사람의 손패가 적으면 공격 카드 우선", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S2", "S9", "S10", "S4", "H3"}, {"C3", "C4"}, {"D3", "D4", "D5"}}, "S5")
		if m := choose(g); !m.Play || m.Card != "S2" {
			t.Fatalf("수 = %+v, want S2", m)
		}
		// 원카드인 사람 앞에서는 조커도 쓴다
		g.Players[0].Hand = []OCCard{"S9", "S10", "JB", "H3"}
		g.Players[1].Hand = []OCCard{"C3"}
		if m := choose(g); !m.Play || m.Card != "JB" {
			t.Fatalf("수 = %+v, want JB", m)
		}
	})

	t.Run("이어 낼 카드가 없는 K 는 피한다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S13", "S9", "H3", "D4"}, {"C3", "C4", "C5"}, {"D3", "D5", "D6"}}, "S5")
		if m := choose(g); !m.Play || m.Card != "S13" {
			t.Fatalf("수 = %+v, want S13 (이어서 S9)", m)
		}
		// ♠K 와 ♥5 를 둘 다 낼 수 있지만 K 뒤에 이어 낼 카드가 없다
		g.Players[0].Hand = []OCCard{"S13", "H5", "D4", "C8"}
		for i := 0; i < 20; i++ {
			if m := choose(g); !m.Play || m.Card != "H5" {
				t.Fatalf("수 = %+v, want H5", m)
			}
		}
	})

	t.Run("마지막 한 장은 바로 낸다", func(t *testing.T) {
		g := ocRigged(t, [][]OCCard{{"S7"}, {"C3", "C4", "C5"}}, "S5")
		m := choose(g)
		if !m.Play || m.Card != "S7" || !ocValidSuit(m.Suit) {
			t.Fatalf("수 = %+v, want S7 과 무늬", m)
		}
		if err := g.Play(0, m.Card, m.Suit); err != nil || g.Phase != OCPhaseGameOver {
			t.Fatalf("마지막 카드: err=%v phase=%s", err, g.Phase)
		}
	})
}

// ==================== 봇전 시뮬레이션 ====================

// ocSimPolicy 한 좌석의 수 선택
type ocSimPolicy func(g *OCGame, seat int, rng *rand.Rand) ocBotMove

// ocPolicyBot 서버 연습봇과 같은 판단
func ocPolicyBot(g *OCGame, seat int, rng *rand.Rand) ocBotMove {
	return ocBotChoose(ocSimState(g, seat), rng)
}

// ocPolicyRandom 무작위 합법 수. 낼 수 있는 카드가 있으면 그중 하나를
// 고르고(7 의 무늬도 무작위), 없으면 받는다. 낼 수 있으면 반드시 낸다는
// 점에서 "받기까지 섞어 고르는" 봇보다 센 기준선이다.
func ocPolicyRandom(g *OCGame, seat int, rng *rand.Rand) ocBotMove {
	playable := g.Playable(seat)
	if len(playable) == 0 {
		return ocBotMove{}
	}
	move := ocBotMove{Play: true, Card: playable[rng.Intn(len(playable))]}
	if ocRank(move.Card) == ocRankSeven {
		move.Suit = ocSuits[rng.Intn(len(ocSuits))]
	}
	return move
}

// ocPolicyUniform 받기를 포함한 모든 합법 수 가운데 균등하게 고른다
func ocPolicyUniform(g *OCGame, seat int, rng *rand.Rand) ocBotMove {
	playable := g.Playable(seat)
	i := rng.Intn(len(playable) + 1)
	if i == len(playable) {
		return ocBotMove{}
	}
	move := ocBotMove{Play: true, Card: playable[i]}
	if ocRank(move.Card) == ocRankSeven {
		move.Suit = ocSuits[rng.Intn(len(ocSuits))]
	}
	return move
}

// ocSimMaxTurns 한 판의 차례 상한. 넘으면 완주 실패로 센다.
const ocSimMaxTurns = 5000

// ocSimulate 좌석별 정책으로 한 판을 끝까지 돌린다. 매 행동 뒤에 불변식
// (54장 보존·중복 없음 등)을 검사하고, 정책이 고른 수가 거부되면 실패한다.
// (차례 수, 승자 좌석, 완주 여부)를 돌려준다.
func ocSimulate(t *testing.T, policies []ocSimPolicy, rng *rand.Rand) (int, int, bool) {
	t.Helper()
	g := ocNewStarted(t, len(policies), rng)
	if err := ocCheckInvariant(g); err != nil {
		t.Fatalf("시작 직후: %v", err)
	}
	for g.Turns < ocSimMaxTurns {
		if g.Phase == OCPhaseGameOver {
			if g.WinnerSeat < 0 || len(g.Players[g.WinnerSeat].Hand) != 0 {
				t.Fatalf("승자 seat%d 의 손패가 남았다", g.WinnerSeat)
			}
			ranking := g.Ranking()
			if ranking[0].Seat != g.WinnerSeat {
				t.Fatalf("순위 1위 = seat%d, 승자 = seat%d", ranking[0].Seat, g.WinnerSeat)
			}
			return g.Turns, g.WinnerSeat, true
		}
		seat := g.CurrentSeat
		before := g.Turns
		move := policies[seat](g, seat, rng)
		var err error
		if move.Play {
			err = g.Play(seat, move.Card, move.Suit)
		} else {
			err = g.Draw(seat, rng)
		}
		if err != nil {
			t.Fatalf("seat%d 의 수 %+v 가 거부됐다: %v (top=%s suit=%q pending=%d hand=%v)",
				seat, move, err, g.Top(), g.ActiveSuit, g.PendingDraw, g.Players[seat].Hand)
		}
		if g.Turns != before+1 {
			t.Fatalf("행동 한 번에 차례 수가 %d → %d", before, g.Turns)
		}
		if err := ocCheckInvariant(g); err != nil {
			t.Fatalf("%d번째 차례 뒤 (seat%d %+v): %v", g.Turns, seat, move, err)
		}
		g.DrainEvents()
	}
	return g.Turns, -1, false
}

func ocPolicies(n int, p ocSimPolicy) []ocSimPolicy {
	out := make([]ocSimPolicy, n)
	for i := range out {
		out[i] = p
	}
	return out
}

// TestOCBotGames4 4인 봇전 200판. 완주율·평균 차례 수·좌석별 승수를 숫자로
// 고정한다. 매 행동 뒤에 54장 보존 불변식을 검사한다.
func TestOCBotGames4(t *testing.T) {
	rng := ocRNG()
	const games = 200
	done, total, minT, maxT := 0, 0, 1<<30, 0
	wins := make([]int, 4)
	for i := 0; i < games; i++ {
		turns, winner, ok := ocSimulate(t, ocPolicies(4, ocPolicyBot), rng)
		if !ok {
			continue
		}
		done++
		total += turns
		wins[winner]++
		if turns < minT {
			minT = turns
		}
		if turns > maxT {
			maxT = turns
		}
	}
	avg := float64(total) / float64(done)
	t.Logf("4인 봇전 %d판: 완주 %d판 (%.1f%%), 평균 %.1f차례 (최소 %d / 최대 %d), 좌석별 승수 %v",
		games, done, 100*float64(done)/games, avg, minT, maxT, wins)
	if done != games {
		t.Fatalf("완주 %d/%d", done, games)
	}
	if avg < 15 || avg > 400 {
		t.Fatalf("평균 차례 수 %.1f 가 이상하다", avg)
	}
	for seat, w := range wins {
		// 기대값 50, 표준편차 약 6.1. 4 표준편차 밖이면 좌석 쏠림이다
		if w < 26 || w > 74 {
			t.Fatalf("seat%d 승수 %d, 좌석 쏠림 %v", seat, w, wins)
		}
	}
}

// TestOCBotVsRandom 연습봇 1명이 무작위 합법 수 봇 3명을 상대로 25% 보다
// 뚜렷이 많이 이기는지. 봇의 좌석은 판마다 돌린다.
func TestOCBotVsRandom(t *testing.T) {
	baselines := []struct {
		name   string
		policy ocSimPolicy
		min    float64
	}{
		{"낼 수 있으면 반드시 내는 무작위 봇", ocPolicyRandom, 0.30},
		{"받기까지 섞어 고르는 무작위 봇", ocPolicyUniform, 0.40},
	}
	for _, base := range baselines {
		t.Run(base.name, func(t *testing.T) {
			rng := ocRNG()
			const games = 2000
			done, botWins, total := 0, 0, 0
			for i := 0; i < games; i++ {
				botSeat := i % 4
				policies := ocPolicies(4, base.policy)
				policies[botSeat] = ocPolicyBot
				turns, winner, ok := ocSimulate(t, policies, rng)
				if !ok {
					continue
				}
				done++
				total += turns
				if winner == botSeat {
					botWins++
				}
			}
			rate := float64(botWins) / float64(done)
			t.Logf("연습봇 1 대 %s 3: %d판 완주 %d판, 봇 승 %d판 (%.1f%%), 평균 %.1f차례",
				base.name, games, done, botWins, 100*rate, float64(total)/float64(done))
			if done != games {
				t.Fatalf("완주 %d/%d", done, games)
			}
			if rate < base.min {
				t.Fatalf("봇 승률 %.1f%%, 기준 %.0f%% 에 못 미친다", 100*rate, 100*base.min)
			}
		})
	}
}

// TestOCBotGamesOtherSizes 2인·3인·5인·6인 봇전도 각각 50판을 완주한다
func TestOCBotGamesOtherSizes(t *testing.T) {
	rng := ocRNG()
	for _, n := range []int{2, 3, 5, 6} {
		const games = 50
		done, total := 0, 0
		wins := make([]int, n)
		for i := 0; i < games; i++ {
			turns, winner, ok := ocSimulate(t, ocPolicies(n, ocPolicyBot), rng)
			if !ok {
				continue
			}
			done++
			total += turns
			wins[winner]++
		}
		t.Logf("%d인 봇전 %d판: 완주 %d판, 평균 %.1f차례, 좌석별 승수 %v",
			n, games, done, float64(total)/float64(done), wins)
		if done != games {
			t.Fatalf("%d인전 완주 %d/%d", n, done, games)
		}
	}
}

// ocPolicyLazy 낼 수 있어도 다섯 번에 한 번은 받기를 고르는 무작위 봇
// (낼 카드가 있을 때의 자발적 받기 경로를 돌리기 위한 것)
func ocPolicyLazy(g *OCGame, seat int, rng *rand.Rand) ocBotMove {
	if rng.Intn(5) == 0 {
		return ocBotMove{}
	}
	return ocPolicyRandom(g, seat, rng)
}

// TestOCRandomPlayAlwaysEnds 인원별 무작위 대국. 낼 수 있으면 내는 무작위
// 봇끼리는 모든 인원에서 완주해야 한다.
//
// 자발적으로 받기를 섞는 봇은 완주를 요구하지 않는다. 공격 카드의 값을 모두
// 더하면 32장이라, 아무렇게나 두면 내는 장수와 받는 장수가 비슷해져 손패가
// 줄지 않는 판이 나온다 (2인전에서 특히 그렇다). 교착이 아니라 수를 못 두는
// 것이므로 여기서는 불변식과 수의 합법성만 본다 (ocSimulate 가 검사한다).
func TestOCRandomPlayAlwaysEnds(t *testing.T) {
	rng := ocRNG()
	for n := OCMinPlayers; n <= OCMaxPlayers; n++ {
		const games = 50
		done, total := 0, 0
		for i := 0; i < games; i++ {
			turns, _, ok := ocSimulate(t, ocPolicies(n, ocPolicyRandom), rng)
			if ok {
				done++
				total += turns
			}
		}
		if done != games {
			t.Fatalf("%d인 무작위 대국 완주 %d/%d", n, done, games)
		}
		t.Logf("%d인 무작위 %d판 완주, 평균 %.1f차례", n, games, float64(total)/float64(done))

		const lazyGames = 20
		lazyDone := 0
		for i := 0; i < lazyGames; i++ {
			if _, _, ok := ocSimulate(t, ocPolicies(n, ocPolicyLazy), rng); ok {
				lazyDone++
			}
		}
		t.Logf("%d인 무작위(가끔 받기) %d판 가운데 %d판이 %d차례 안에 끝남, 불변식 위반 없음",
			n, lazyGames, lazyDone, ocSimMaxTurns)
	}
}
