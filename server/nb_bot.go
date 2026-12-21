package server

import (
	"math/rand"
	"time"
)

// ==================== 숫자 야구 연습봇 ====================

// nbBotState 봇이 쓰는 최소 스냅샷
type nbBotState struct {
	YourSide    string    `json:"yourSide"`
	CurrentSide string    `json:"currentSide"`
	Phase       string    `json:"phase"`
	YouReady    bool      `json:"youReady"`
	YourGuesses []NBGuess `json:"yourGuesses"`
}

// nbBrain 지금까지의 결과와 모순되지 않는 후보(720개에서 시작) 중 하나를 무작위로 고른다.
// 기억을 따로 두지 않고 스냅샷의 yourGuesses 만으로 매번 후보를 다시 좁힌다.
type nbBrain struct {
	rng *rand.Rand
}

func newNBBrain(rng *rand.Rand) *nbBrain {
	return &nbBrain{rng: rng}
}

func (b *nbBrain) decide(msg NBMessage) *NBMessage {
	if msg.Type != NBMsgGameState {
		return nil
	}
	state, ok := botPayloadAs[nbBotState](msg.Payload)
	if !ok || state.YourSide == "" {
		return nil
	}

	// 비밀 숫자를 아직 안 정했으면 먼저 정한다
	if state.Phase == string(NBPhaseSetup) {
		if state.YouReady {
			return nil
		}
		return &NBMessage{Type: NBMsgSetSecret, Payload: NBSetSecretPayload{Secret: nbRandomNumber(b.rng)}}
	}

	if state.Phase != string(NBPhasePlay) || state.CurrentSide != state.YourSide {
		return nil
	}
	guess, ok := nbPickGuess(b.rng, state.YourGuesses)
	if !ok {
		return nil
	}
	return &NBMessage{Type: NBMsgGuess, Payload: NBGuessPayload{Guess: guess}}
}

// nbRandomNumber 규칙에 맞는 숫자 하나를 무작위로 뽑는다
func nbRandomNumber(rng *rand.Rand) string {
	return nbAllNumbers[rng.Intn(len(nbAllNumbers))]
}

// nbCandidates 지금까지의 추리 결과와 모순되지 않는 숫자 전부.
// 후보 c 가 정답이라면 과거 추리마다 같은 스트라이크·볼이 나왔어야 한다.
// 서버의 nbAllNumbers·nbScore 를 그대로 쓰므로 규칙이 어긋날 일이 없다.
func nbCandidates(history []NBGuess) []string {
	candidates := []string{}
	for _, c := range nbAllNumbers {
		consistent := true
		for _, h := range history {
			strike, ball := nbScore(c, h.Guess)
			if strike != h.Strike || ball != h.Ball {
				consistent = false
				break
			}
		}
		if consistent {
			candidates = append(candidates, c)
		}
	}
	return candidates
}

// nbPickGuess 다음 추리. 후보가 남아 있으면 그중 하나를,
// 없으면(기록이 서로 모순일 때만 생긴다) 아직 안 해 본 숫자 하나를 고른다.
func nbPickGuess(rng *rand.Rand, history []NBGuess) (string, bool) {
	if candidates := nbCandidates(history); len(candidates) > 0 {
		// 이미 했던 추리는 후보에 남지 않는다. 3스트라이크가 아니었던 숫자는 자기 자신과 모순이고,
		// 3스트라이크였다면 그 라운드에 판이 끝나 다시 물을 일이 없다.
		return candidates[rng.Intn(len(candidates))], true
	}

	tried := map[string]bool{}
	for _, h := range history {
		tried[h.Guess] = true
	}
	untried := []string{}
	for _, c := range nbAllNumbers {
		if !tried[c] {
			untried = append(untried, c)
		}
	}
	if len(untried) == 0 {
		return "", false
	}
	return untried[rng.Intn(len(untried))], true
}

// spawnBot 방의 남은 자리에 연습봇을 앉힌다 (허브 고루틴에서 호출).
// 봇의 비밀 숫자는 startGame 이 곧바로 정한다.
func (h *NBHub) spawnBot(room *nbRoom) {
	bot := &NBClient{wsClient: newBotWSClient(), Hub: h}
	side, err := room.Game.AddPlayer(bot.Name)
	if err != nil {
		return
	}
	bot.GameID = room.Game.ID
	bot.Side = side
	room.Clients[side] = bot
	h.sessions[bot.SessionID] = bot

	h.broadcastJoined(room, side, bot.Name)

	brain := newNBBrain(rand.New(rand.NewSource(time.Now().UnixNano())))
	go runBot(bot.Send,
		brain.decide,
		func(m NBMessage) { h.gameMessage <- NBGameMessage{Client: bot, Message: m} },
		func(m NBMessage) bool { return m.Type == NBMsgGameOver || m.Type == NBMsgSessionExpired })
}

// nbRoomHasBot 방에 연습봇이 있는지 (ntfy 억제·전적 기록 판단용)
func nbRoomHasBot(room *nbRoom) bool {
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			return true
		}
	}
	return false
}
