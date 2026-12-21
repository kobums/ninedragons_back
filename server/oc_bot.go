package server

import (
	"fmt"
	"math/rand"
	"time"
)

// ==================== 원카드 연습봇 ====================
//
// 스냅샷(oc_game_state)만 보고 반응한다. 봇도 사람과 같은 조건이라 자기
// 손패(yourHand)와 공개 정보만 안다. 낼 수 있는 카드는 서버 검증과 같은
// 함수(ocPlayable)로 계산하므로 구조적으로 불법 수를 둘 수 없다.
//
//   - 낼 수 있으면 뽑지 않는다.
//   - 받을 카드가 쌓여 있으면 방어한다. 값이 낮은 카드부터 쓰고 조커는 아낀다.
//   - 다음 사람의 손패가 적으면(2장 이하) 공격 카드를 먼저 낸다.
//   - 7 과 조커는 다른 낼 카드가 없을 때를 위해 아낀다.
//   - 7 로 바꿀 무늬는 남은 손패에 가장 많은 무늬.
//   - 그 밖에는 낸 뒤에도 이어 낼 카드가 많이 남는 쪽을 고른다. K 처럼 한 번
//     더 하는 카드는 이어 낼 카드가 있을 때만 좋게 본다.
//
// 같은 차례에 스냅샷이 여러 번 와도(끊김 알림·관전 입장 등) 한 번만
// 응답하도록 차례 식별키로 중복을 걸러낸다.

// ocBotLowHand 이 장수 이하면 "손패가 적다"고 보고 공격을 서두른다
const ocBotLowHand = 2

// ocBotPlayerView 봇이 스냅샷에서 꺼내 쓰는 좌석 정보
type ocBotPlayerView struct {
	Seat      int `json:"seat"`
	HandCount int `json:"handCount"`
}

// ocBotState 봇이 상태 스냅샷에서 꺼내 쓰는 최소 정보
type ocBotState struct {
	YourSeat    int               `json:"yourSeat"`
	Phase       OCPhase           `json:"phase"`
	CurrentSeat int               `json:"currentSeat"`
	EndsAt      int64             `json:"endsAt"`
	Direction   int               `json:"direction"`
	DeckLeft    int               `json:"deckLeft"`
	Top         string            `json:"top"`
	ActiveSuit  string            `json:"activeSuit"`
	PendingDraw int               `json:"pendingDraw"`
	YourHand    []string          `json:"yourHand"`
	Players     []ocBotPlayerView `json:"players"`
}

// ocBrain 스냅샷 기반 판단 (봇 대체 좌석도 같은 두뇌를 쓴다)
type ocBrain struct {
	rng *rand.Rand
	// lastKey 마지막으로 응답한 차례 식별키 (중복 응답 방지)
	lastKey string
}

func newOCBrain() *ocBrain {
	return &ocBrain{rng: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

// decide 공용 러너 계약. 자기 차례의 스냅샷에만 반응한다.
func (b *ocBrain) decide(msg OCMessage) *OCMessage {
	if msg.Type != OCMsgGameState {
		return nil
	}
	state, ok := botPayloadAs[ocBotState](msg.Payload)
	if !ok {
		return nil
	}
	me := state.YourSeat
	if state.Phase != OCPhaseTurn || me < 0 || me >= len(state.Players) || state.CurrentSeat != me {
		return nil
	}
	if b.handled(ocStateKey(state)) {
		return nil
	}
	return ocBotMessage(ocBotChoose(state, b.rng))
}

// ocBotMove 봇이 고른 한 수. Play 가 false 면 카드 받기.
type ocBotMove struct {
	Play bool
	Card OCCard
	Suit string
}

// ocBotMessage 고른 수를 클라이언트 메시지로 바꾼다
func ocBotMessage(m ocBotMove) *OCMessage {
	if !m.Play {
		return &OCMessage{Type: OCMsgDraw}
	}
	return &OCMessage{Type: OCMsgPlay, Payload: OCPlayPayload{Card: string(m.Card), Suit: m.Suit}}
}

// ocStateKey 차례 식별키. 마감 시각(endsAt)만으로는 두 차례가 같은 밀리초에
// 열릴 때 키가 겹치므로, 행동이 있으면 반드시 달라지는 값들(맨 위 카드·
// 받을 카드·덱 잔량·손패 장수)을 함께 넣는다.
func ocStateKey(s ocBotState) string {
	hands := ""
	for _, p := range s.Players {
		hands += fmt.Sprintf("%d,", p.HandCount)
	}
	return fmt.Sprintf("%d|%d|%d|%s|%s|%d|%d|%d|%s",
		s.EndsAt, s.CurrentSeat, s.Direction, s.Top, s.ActiveSuit,
		s.PendingDraw, s.DeckLeft, len(s.YourHand), hands)
}

// handled 같은 차례에 이미 응답했는지. 처음이면 키를 기록한다.
func (b *ocBrain) handled(key string) bool {
	if b.lastKey == key {
		return true
	}
	b.lastKey = key
	return false
}

// ocBotNextCount 현재 방향으로 내 다음 사람의 손패 장수
func ocBotNextCount(s ocBotState, steps int) int {
	n := len(s.Players)
	if n == 0 {
		return 0
	}
	dir := s.Direction
	if dir == 0 {
		dir = 1
	}
	seat := ((s.YourSeat+dir*steps)%n + n) % n
	return s.Players[seat].HandCount
}

// ocBotWithout 손패에서 카드 한 장을 뺀 사본
func ocBotWithout(hand []OCCard, card OCCard) []OCCard {
	rest := make([]OCCard, 0, len(hand))
	removed := false
	for _, c := range hand {
		if !removed && c == card {
			removed = true
			continue
		}
		rest = append(rest, c)
	}
	return rest
}

// ocBotBestSuit 손패에 가장 많은 무늬 (조커 제외). 무늬 카드가 없으면 fallback.
func ocBotBestSuit(hand []OCCard, fallback string) string {
	counts := map[string]int{}
	for _, c := range hand {
		if suit := ocSuit(c); suit != "" {
			counts[suit]++
		}
	}
	best, bestN := fallback, 0
	for _, suit := range ocSuits { // 고정 순서라 동률이어도 결과가 흔들리지 않는다
		if counts[suit] > bestN {
			best, bestN = suit, counts[suit]
		}
	}
	return best
}

// ocBotChoose 자기 차례의 수 선택. 낼 수 있는 카드는 서버의 ocPlayable 로만
// 구하므로 여기서 고른 카드는 언제나 합법이다.
func ocBotChoose(s ocBotState, rng *rand.Rand) ocBotMove {
	hand := make([]OCCard, 0, len(s.YourHand))
	for _, code := range s.YourHand {
		hand = append(hand, OCCard(code))
	}
	top := OCCard(s.Top)
	playable := ocPlayable(hand, top, s.ActiveSuit, s.PendingDraw)
	if len(playable) == 0 {
		return ocBotMove{}
	}

	play := func(card OCCard) ocBotMove {
		move := ocBotMove{Play: true, Card: card}
		if ocRank(card) == ocRankSeven {
			move.Suit = ocBotBestSuit(ocBotWithout(hand, card), ocSuit(card))
		}
		return move
	}

	// 1) 받을 카드가 쌓여 있다. 방어할 수 있으면 방어한다.
	// 값이 낮은 카드부터 쓰고 조커는 마지막까지 아낀다.
	if s.PendingDraw > 0 {
		best := playable[0]
		for _, c := range playable[1:] {
			if ocAttackValue(c) < ocAttackValue(best) {
				best = c
			}
		}
		return play(best)
	}

	var normals, sevens, jokers, attacks []OCCard
	for _, c := range playable {
		switch {
		case ocIsJoker(c):
			jokers = append(jokers, c)
		case ocRank(c) == ocRankSeven:
			sevens = append(sevens, c)
		default:
			normals = append(normals, c)
			if ocAttackValue(c) > 0 {
				attacks = append(attacks, c)
			}
		}
	}

	// 2) 다음 사람의 손패가 적으면 공격 카드를 먼저 낸다 (값이 큰 것부터).
	// 원카드(1장)인 사람 앞에서는 조커도 아끼지 않는다.
	players := len(s.Players)
	nextCount := ocBotNextCount(s, 1)
	if nextCount <= ocBotLowHand && len(hand) > 1 {
		if len(attacks) > 0 {
			best := attacks[0]
			for _, c := range attacks[1:] {
				if ocAttackValue(c) > ocAttackValue(best) {
					best = c
				}
			}
			return play(best)
		}
		if nextCount == 1 && len(jokers) > 0 {
			return play(jokers[0]) // 정렬 순서상 흑백 조커가 먼저다
		}
	}

	// 3) 일반 카드 가운데 낸 뒤에도 이어 낼 카드가 많이 남는 쪽을 고른다
	if len(normals) > 0 {
		best, bestScore := normals[0], -1e9
		for _, c := range normals {
			rest := ocBotWithout(hand, c)
			follow := len(ocPlayable(rest, c, ocSuit(c), 0))
			score := float64(follow) + rng.Float64()*0.5

			rank := ocRank(c)
			again := rank == ocRankKing || (players == 2 && (rank == ocRankJack || rank == ocRankQueen))
			switch {
			case len(rest) == 0:
				score += 100 // 마지막 카드
			case again && follow > 0:
				score += 4 // 한 번 더 해서 바로 이어 낸다
			case again:
				score -= 6 // 이어 낼 카드가 없으면 한 장을 받아야 한다
			case rank == ocRankJack && nextCount <= ocBotLowHand:
				score += 3 // 손패가 적은 다음 사람을 건너뛴다
			case rank == ocRankQueen && nextCount <= ocBotLowHand &&
				ocBotNextCount(s, -1) > nextCount:
				score += 2 // 손패가 적은 사람에게서 차례를 돌린다
			case ocAttackValue(c) > 0 && len(hand) > 3:
				score -= 1 // 공격 카드는 방어에도 쓰이니 급하지 않으면 둔다
			}
			if score > bestScore {
				best, bestScore = c, score
			}
		}
		return play(best)
	}

	// 4) 낼 일반 카드가 없을 때에야 7, 그다음 조커를 쓴다
	if len(sevens) > 0 {
		return play(sevens[rng.Intn(len(sevens))])
	}
	return play(jokers[0])
}

// ==================== 봇 소환 ====================

// spawnOCBot 대기실의 빈 좌석에 연습봇을 앉힌다 (허브 고루틴에서 호출)
func (h *OCHub) spawnOCBot(room *ocRoom, name string) bool {
	bot := &OCClient{wsClient: newBotWSClient(), Hub: h}
	bot.Name = name
	seat, err := room.Game.AddPlayer(name)
	if err != nil {
		return false
	}
	bot.GameID = room.Game.ID
	bot.Seat = seat
	room.Clients[seat] = bot
	h.sessions[bot.SessionID] = bot
	h.runOCBot(bot)
	return true
}

// takeoverOCBot 유예 만료 좌석을 이어받는 연습봇. 이름·좌석을 유지한다.
func (h *OCHub) takeoverOCBot(room *ocRoom, seat int, name string) *OCClient {
	bot := &OCClient{wsClient: newBotWSClient(), Hub: h}
	bot.Name = name
	bot.GameID = room.Game.ID
	bot.Seat = seat
	h.runOCBot(bot)
	return bot
}

// runOCBot 공용 러너 기동. 게임 종료·세션 만료 신호에 스스로 끝난다.
func (h *OCHub) runOCBot(bot *OCClient) {
	brain := newOCBrain()
	go runBot(bot.Send,
		brain.decide,
		func(m OCMessage) { h.gameMessage <- OCGameMessage{Client: bot, Message: m} },
		func(m OCMessage) bool { return m.Type == OCMsgGameOver || m.Type == OCMsgSessionExpired })
}

// ocRoomHasBot 방에 연습봇이 있는지 (ntfy 억제·전적 기록용)
func ocRoomHasBot(room *ocRoom) bool {
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			return true
		}
	}
	return false
}
