package server

import (
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"time"
)

// ==================== 원카드 순수 규칙 ====================
//
// 덱·차례·낼 수 있는 카드·공격 누적·특수 카드·종료만 다룬다. 클라이언트와
// 타이머를 모르며, 허브(oc_hub.go)가 마감을 걸고 이벤트 큐(DrainEvents)를
// 방송한다.
//
// 진행 모델: 차례인 사람이 카드 한 장을 내거나(Play) 받는다(Draw). 둘 다 한
// 차례를 끝낸다. 한 차례에 카드는 한 장만 낸다.
//
//	Play ── 손패 0장 → 즉시 종료 (마지막 카드의 효과는 적용하지 않는다)
//	     ── 공격(2·A·조커) → PendingDraw 누적, 다음 사람
//	     ── J 점프 · Q 방향 반대 · K 한 번 더 · 7 무늬 바꾸기
//	Draw ── PendingDraw 가 있으면 전부 받고 0 으로, 없으면 1장. 다음 사람
//
// 카드 54장은 언제나 (모든 손패 + 덱 + 버린 더미)에 한 장씩만 있다.

// NewOCGame 대기 상태의 새 게임
func NewOCGame(id string) *OCGame {
	return &OCGame{
		ID:          id,
		Players:     []*OCPlayer{},
		Phase:       OCPhaseWaiting,
		Deck:        []OCCard{},
		Discard:     []OCCard{},
		CurrentSeat: -1,
		Direction:   1,
		WinnerSeat:  -1,
	}
}

// AddPlayer 대기실 입장. 좌석 번호를 돌려준다.
func (g *OCGame) AddPlayer(name string) (int, error) {
	if g.Phase != OCPhaseWaiting {
		return -1, errors.New("이미 시작된 게임입니다")
	}
	if len(g.Players) >= OCMaxPlayers {
		return -1, fmt.Errorf("자리가 없습니다 (최대 %d명)", OCMaxPlayers)
	}
	seat := len(g.Players)
	g.Players = append(g.Players, &OCPlayer{Seat: seat, Name: name, Hand: []OCCard{}})
	return seat, nil
}

// RemovePlayer 대기실 퇴장. 좌석을 앞으로 당겨 빈틈을 없앤다.
func (g *OCGame) RemovePlayer(seat int) {
	if g.Phase != OCPhaseWaiting || seat < 0 || seat >= len(g.Players) {
		return
	}
	g.Players = append(g.Players[:seat], g.Players[seat+1:]...)
	for i, p := range g.Players {
		p.Seat = i
	}
}

// CanStart 시작 가능 여부 (호스트 명시 시작, 2인부터)
func (g *OCGame) CanStart() bool {
	return g.Phase == OCPhaseWaiting && len(g.Players) >= OCMinPlayers
}

// ocStartHandSize 시작 손패 장수. 2~4인 7장, 5~6인 5장.
func ocStartHandSize(players int) int {
	if players >= 5 {
		return 5
	}
	return 7
}

// Start 게임 시작. 54장을 섞어 손패를 나누고 덱에서 한 장을 뒤집어 맨 위
// 카드로 삼는다. 조커가 나오면 덱 밑에 넣고 다시 뒤집는다. 시작 카드의
// 효과(공격·특수)는 적용하지 않는다.
func (g *OCGame) Start(rng *rand.Rand) error {
	if !g.CanStart() {
		return fmt.Errorf("%d명 이상 모여야 시작할 수 있습니다", OCMinPlayers)
	}
	n := len(g.Players)
	g.Ready = true
	g.StartedAt = time.Now()

	deck := ocFullDeck()
	rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })

	handSize := ocStartHandSize(n)
	for _, p := range g.Players {
		p.Hand = append([]OCCard{}, deck[:handSize]...)
		deck = deck[handSize:]
	}

	// 조커는 두 장뿐이라 이 반복은 많아야 두 번 돈다
	for ocIsJoker(deck[0]) {
		deck = append(deck[1:], deck[0])
	}
	top := deck[0]
	g.Deck = append([]OCCard{}, deck[1:]...)
	g.Discard = []OCCard{top}

	g.ActiveSuit = ocSuit(top)
	g.PendingDraw = 0
	g.Direction = 1
	g.CurrentSeat = rng.Intn(n)
	g.WinnerSeat = -1
	g.Turns = 0
	g.LastAction = nil
	g.Phase = OCPhaseTurn
	g.StateSeq++
	return nil
}

// ==================== 이벤트 큐 ====================

func (g *OCGame) emit(kind string, seat int, msg string) {
	g.events = append(g.events, OCGameEvent{Kind: kind, Seat: seat, Message: msg})
}

// DrainEvents 쌓인 이벤트를 꺼내고 비운다 (허브가 방송)
func (g *OCGame) DrainEvents() []OCGameEvent {
	evs := g.events
	g.events = nil
	return evs
}

// ==================== 낼 수 있는 카드 ====================

// Top 맨 위 카드 ("" 시작 전)
func (g *OCGame) Top() OCCard {
	if len(g.Discard) == 0 {
		return ""
	}
	return g.Discard[len(g.Discard)-1]
}

// ocCanPlay 카드 한 장을 지금 낼 수 있는지. 검증·스냅샷·봇이 모두 이
// 판정(ocPlayable 경유)을 쓴다.
//
// 받을 카드가 없을 때(pendingDraw == 0):
// 조커는 언제나, activeSuit 가 "" 이면 아무 카드나, 그 밖에는 무늬가
// activeSuit 와 같거나 숫자가 맨 위 카드와 같은 카드.
//
// 받을 카드가 있을 때(pendingDraw > 0)는 방어용 공격 카드뿐이다. 값이 맨 위
// 카드의 값 이상이고, 조커이거나 (맨 위가 조커가 아닐 때) 무늬나 숫자가 맨 위
// 카드와 같은 공격 카드.
//
//	맨 위 2         → 다른 2, 같은 무늬의 A, 조커 둘
//	맨 위 A         → 다른 A, 조커 둘
//	맨 위 흑백 조커 → 컬러 조커
//	맨 위 컬러 조커 → 없음
func ocCanPlay(card, top OCCard, activeSuit string, pendingDraw int) bool {
	if pendingDraw > 0 {
		value := ocAttackValue(card)
		if value == 0 || value < ocAttackValue(top) {
			return false
		}
		if ocIsJoker(card) {
			return true
		}
		if ocIsJoker(top) {
			return false
		}
		return ocSuit(card) == ocSuit(top) || ocRank(card) == ocRank(top)
	}

	if ocIsJoker(card) || activeSuit == "" {
		return true
	}
	return ocSuit(card) == activeSuit || ocRank(card) == ocRank(top)
}

// ocPlayable 손패 가운데 지금 낼 수 있는 카드 (손패 순서 유지, 없으면 [])
func ocPlayable(hand []OCCard, top OCCard, activeSuit string, pendingDraw int) []OCCard {
	out := []OCCard{}
	for _, c := range hand {
		if ocCanPlay(c, top, activeSuit, pendingDraw) {
			out = append(out, c)
		}
	}
	return out
}

// Playable seat 이 지금 낼 수 있는 카드. 자기 차례가 아니면 [].
func (g *OCGame) Playable(seat int) []OCCard {
	if g.Phase != OCPhaseTurn || seat != g.CurrentSeat || seat < 0 || seat >= len(g.Players) {
		return []OCCard{}
	}
	return ocPlayable(g.Players[seat].Hand, g.Top(), g.ActiveSuit, g.PendingDraw)
}

// ==================== 차례 진행 ====================

// seatAfter from 에서 현재 방향으로 steps 칸 떨어진 좌석
func (g *OCGame) seatAfter(from, steps int) int {
	n := len(g.Players)
	if n == 0 {
		return -1
	}
	return ((from+g.Direction*steps)%n + n) % n
}

// NextSeat 현재 방향으로 seat 바로 다음 좌석 (봇·테스트용)
func (g *OCGame) NextSeat(seat int) int {
	return g.seatAfter(seat, 1)
}

// passTurn 차례 하나를 끝내고 next 에게 넘긴다 (next 가 같은 사람일 수 있다)
func (g *OCGame) passTurn(next int) {
	g.Turns++
	g.CurrentSeat = next
	g.Phase = OCPhaseTurn
	g.StateSeq++
}

// finish 손패를 비운 좌석의 승리로 끝낸다
func (g *OCGame) finish(winner int) {
	g.Turns++
	g.WinnerSeat = winner
	g.Phase = OCPhaseGameOver
	g.StateSeq++
}

// Play 자기 차례에 카드 한 장을 낸다. suit 는 7 을 낼 때만 쓴다.
// 검증을 전부 통과한 뒤에만 상태를 바꾼다.
func (g *OCGame) Play(seat int, card OCCard, suit string) error {
	if g.Phase != OCPhaseTurn {
		return errors.New("지금은 카드를 낼 수 없습니다")
	}
	if seat != g.CurrentSeat || seat < 0 || seat >= len(g.Players) {
		return errors.New("자기 차례가 아닙니다")
	}
	p := g.Players[seat]
	index := p.handIndex(card)
	if index < 0 {
		return errors.New("손패에 없는 카드입니다")
	}
	if !ocCanPlay(card, g.Top(), g.ActiveSuit, g.PendingDraw) {
		if g.PendingDraw > 0 {
			return errors.New("지금은 공격을 막는 카드만 낼 수 있습니다")
		}
		return errors.New("지금은 낼 수 없는 카드입니다")
	}
	rank := ocRank(card)
	if rank == ocRankSeven && !ocValidSuit(suit) {
		return errors.New("바꿀 무늬를 골라야 합니다")
	}

	// ---- 여기부터 상태 변경 ----
	p.Hand = append(p.Hand[:index], p.Hand[index+1:]...)
	g.Discard = append(g.Discard, card)

	action := &OCLastActionView{Seat: seat, Kind: OCActionPlay, Card: string(card)}
	label := ocCardLabel(card)
	attack := ocAttackValue(card)

	switch {
	case ocIsJoker(card):
		g.ActiveSuit = ""
	case rank == ocRankSeven:
		g.ActiveSuit = suit
		action.Suit = suit
	default:
		g.ActiveSuit = ocSuit(card)
	}
	g.LastAction = action

	// 마지막 카드는 공격·특수여도 효과 없이 바로 승리다
	if len(p.Hand) == 0 {
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다", p.Name, label))
		g.finish(seat)
		return nil
	}

	next := g.seatAfter(seat, 1)
	switch {
	case attack > 0:
		g.PendingDraw += attack
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다. 받을 카드는 %d장입니다",
			p.Name, label, g.PendingDraw))

	case rank == ocRankSeven:
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다. 무늬는 %s입니다",
			p.Name, label, ocSuitName(suit)))
		g.emit("suit_changed", seat, josaf("무늬가 %s(으)로 바뀌었습니다", ocSuitName(suit)))

	case rank == ocRankJack:
		// 다음 한 사람을 건너뛴다. 2인전에서는 두 칸 뒤가 곧 낸 사람이다.
		skipped := next
		next = g.seatAfter(seat, 2)
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다", p.Name, label))
		g.emit("skipped", skipped, fmt.Sprintf("%s님의 차례를 건너뜁니다", g.Players[skipped].Name))

	case rank == ocRankQueen:
		g.Direction = -g.Direction
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다", p.Name, label))
		if len(g.Players) == 2 {
			// 2인전에서는 방향을 뒤집어도 상대 차례라, 낸 사람이 한 번 더 한다
			next = seat
			g.emit("reversed", seat, fmt.Sprintf("차례 방향이 반대로 바뀌었습니다. %s님이 한 번 더 합니다", p.Name))
		} else {
			next = g.seatAfter(seat, 1)
			g.emit("reversed", seat, "차례 방향이 반대로 바뀌었습니다")
		}

	case rank == ocRankKing:
		next = seat
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다", p.Name, label))
		g.emit("again", seat, fmt.Sprintf("%s님이 한 번 더 합니다", p.Name))

	default:
		g.emit("played", seat, josaf("%s님이 %s을(를) 냈습니다", p.Name, label))
	}

	if len(p.Hand) == 1 {
		g.emit("one_card", seat, fmt.Sprintf("%s님 원카드", p.Name))
	}
	g.passTurn(next)
	return nil
}

// Draw 자기 차례에 카드를 받는다. 받을 카드가 쌓여 있으면 전부, 없으면 1장.
// 낼 카드가 있어도 고를 수 있고, 받은 카드는 바로 낼 수 없다 (차례 종료).
func (g *OCGame) Draw(seat int, rng *rand.Rand) error {
	if g.Phase != OCPhaseTurn {
		return errors.New("지금은 카드를 받을 수 없습니다")
	}
	if seat != g.CurrentSeat || seat < 0 || seat >= len(g.Players) {
		return errors.New("자기 차례가 아닙니다")
	}
	p := g.Players[seat]

	penalty := g.PendingDraw > 0
	want := 1
	if penalty {
		want = g.PendingDraw
	}
	got := g.drawCards(p, want, rng)

	kind, eventKind := OCActionDraw, "drew"
	if penalty {
		kind, eventKind = OCActionPenalty, "penalty"
		g.PendingDraw = 0
		// 공격을 다 받고 나면 맨 위가 조커일 때 아무 카드나 낼 수 있다.
		// 그 밖에는 맨 위 카드의 무늬(7 이었으면 고른 무늬)가 그대로 이어진다.
		if ocIsJoker(g.Top()) {
			g.ActiveSuit = ""
		}
	}
	g.LastAction = &OCLastActionView{Seat: seat, Kind: kind, Count: got}
	if got > 0 {
		g.emit(eventKind, seat, fmt.Sprintf("%s님이 %d장을 받았습니다", p.Name, got))
	} else {
		g.emit(eventKind, seat, fmt.Sprintf("%s님이 받을 카드가 없어 차례를 넘겼습니다", p.Name))
	}

	g.passTurn(g.seatAfter(seat, 1))
	return nil
}

// AutoDraw 차례 제한 시간 초과. oc_draw 와 같은 처리를 한다 (허브 마감 경로).
func (g *OCGame) AutoDraw(rng *rand.Rand) {
	if g.Phase != OCPhaseTurn || g.CurrentSeat < 0 || g.CurrentSeat >= len(g.Players) {
		return
	}
	g.Draw(g.CurrentSeat, rng)
}

// drawCards 덱 맨 위부터 n장을 손패에 넣고 실제로 받은 장수를 돌려준다.
// 덱이 떨어지면 버린 더미를 섞어 덱으로 만들고, 그래도 모자라면 있는 만큼만.
func (g *OCGame) drawCards(p *OCPlayer, n int, rng *rand.Rand) int {
	got := 0
	for got < n {
		if len(g.Deck) == 0 && !g.reshuffle(rng) {
			break
		}
		p.Hand = append(p.Hand, g.Deck[0])
		g.Deck = g.Deck[1:]
		got++
	}
	return got
}

// reshuffle 버린 더미에서 맨 위 카드만 남기고 섞어 덱으로 만든다.
// 섞을 카드가 없으면 false.
func (g *OCGame) reshuffle(rng *rand.Rand) bool {
	if len(g.Discard) <= 1 {
		return false
	}
	top := g.Discard[len(g.Discard)-1]
	deck := append([]OCCard{}, g.Discard[:len(g.Discard)-1]...)
	rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	g.Deck = deck
	g.Discard = []OCCard{top}
	g.emit("reshuffled", -1, "버린 더미를 섞어 덱을 새로 만들었습니다")
	return true
}

// ==================== 결과 ====================

// Ranking 남은 장수 오름차순, 같으면 좌석 순. 남은 손패를 공개한다.
func (g *OCGame) Ranking() []OCRankingView {
	ranking := make([]OCRankingView, 0, len(g.Players))
	for _, p := range g.Players {
		ranking = append(ranking, OCRankingView{
			Seat:      p.Seat,
			Name:      p.Name,
			HandCount: len(p.Hand),
			Hand:      ocSortedCodes(p.Hand),
		})
	}
	sort.SliceStable(ranking, func(i, j int) bool {
		if ranking[i].HandCount != ranking[j].HandCount {
			return ranking[i].HandCount < ranking[j].HandCount
		}
		return ranking[i].Seat < ranking[j].Seat
	})
	return ranking
}
