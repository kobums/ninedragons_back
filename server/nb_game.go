package server

import (
	"errors"
	"fmt"
	"time"
)

// NewNBGame 로비 상태의 새 게임
func NewNBGame(id string) *NBGame {
	return &NBGame{
		ID:      id,
		Names:   map[NBSide]string{},
		Phase:   NBPhaseLobby,
		Secrets: map[NBSide]string{},
		Guesses: map[NBSide][]NBGuess{NBFirst: {}, NBSecond: {}},
		Solved:  map[NBSide]bool{},
	}
}

// AddPlayer 입장. 먼저 온 사람이 first(선공). 봇전은 사람이 먼저 앉으므로 사람이 first.
func (g *NBGame) AddPlayer(name string) (NBSide, error) {
	if g.Phase != NBPhaseLobby {
		return "", errors.New("이미 시작된 게임입니다")
	}
	if _, ok := g.Names[NBFirst]; !ok {
		g.Names[NBFirst] = name
		return NBFirst, nil
	}
	if _, ok := g.Names[NBSecond]; !ok {
		g.Names[NBSecond] = name
		return NBSecond, nil
	}
	return "", errors.New("자리가 없습니다")
}

// IsReady 게임 시작 준비 확인
func (g *NBGame) IsReady() bool {
	return len(g.Names) == 2
}

// Start 비밀 숫자를 정하는 단계로 들어간다. 둘 다 정하면 SetSecret 이 play 로 넘긴다.
func (g *NBGame) Start() error {
	if !g.IsReady() {
		return errors.New("시작할 수 없습니다 (2명 필요)")
	}
	g.CurrentSide = NBFirst
	g.Round = 1
	g.Phase = NBPhaseSetup
	g.Ready = true
	g.StartedAt = time.Now()
	return nil
}

// nbValidateNumber 비밀 숫자·추리 공통 검증: 정확히 3글자, 전부 숫자, 서로 다름
func nbValidateNumber(s string) error {
	if len(s) != NBDigits {
		return fmt.Errorf("숫자는 %d자리여야 합니다", NBDigits)
	}
	seen := [10]bool{}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return errors.New("숫자만 쓸 수 있습니다")
		}
		if seen[c-'0'] {
			return errors.New("서로 다른 숫자를 써야 합니다")
		}
		seen[c-'0'] = true
	}
	return nil
}

// nbAllNumbers 규칙에 맞는 숫자 전부 (720개, 오름차순).
// 검증 함수를 그대로 통과한 것만 담으므로 봇이 여기서 고르면 불법 수가 될 수 없다.
var nbAllNumbers = func() []string {
	all := []string{}
	for n := 0; n < 1000; n++ {
		s := fmt.Sprintf("%0*d", NBDigits, n)
		if nbValidateNumber(s) == nil {
			all = append(all, s)
		}
	}
	return all
}()

// nbScore secret 에 대한 guess 의 스트라이크(자리와 숫자가 모두 맞음)·볼(숫자만 맞음) 수.
// 둘 다 검증을 통과한 숫자여야 한다.
func nbScore(secret, guess string) (strike, ball int) {
	for i := 0; i < len(guess); i++ {
		for j := 0; j < len(secret); j++ {
			if guess[i] != secret[j] {
				continue
			}
			if i == j {
				strike++
			} else {
				ball++
			}
		}
	}
	return strike, ball
}

// SetSecret 비밀 숫자를 정한다. setup 단계에서 한 번만 가능하고, 둘 다 정하면 play 로 넘어간다.
func (g *NBGame) SetSecret(side NBSide, secret string) error {
	if g.Phase != NBPhaseSetup {
		return errors.New("지금은 비밀 숫자를 정할 수 없습니다")
	}
	if _, ok := g.Names[side]; !ok {
		return errors.New("참가자가 아닙니다")
	}
	if _, ok := g.Secrets[side]; ok {
		return errors.New("이미 비밀 숫자를 정했습니다")
	}
	if err := nbValidateNumber(secret); err != nil {
		return err
	}

	g.Secrets[side] = secret
	if len(g.Secrets) == 2 {
		g.Phase = NBPhasePlay
		g.CurrentSide = NBFirst
		g.Round = 1
	}
	return nil
}

// Guess 상대의 비밀 숫자를 추리한다.
// 판정은 라운드 단위다. first 가 맞혀도 second 가 그 라운드의 추리를 마친 뒤에 끝난다.
// 게임이 끝나면 CurrentSide 를 비워 어느 쪽 차례도 아니게 한다.
func (g *NBGame) Guess(side NBSide, guess string) (NBGuess, error) {
	if g.Phase != NBPhasePlay {
		return NBGuess{}, errors.New("지금은 추리할 수 없습니다")
	}
	if side != g.CurrentSide {
		return NBGuess{}, errors.New("당신의 차례가 아닙니다")
	}
	if err := nbValidateNumber(guess); err != nil {
		return NBGuess{}, err
	}
	for _, prev := range g.Guesses[side] {
		if prev.Guess == guess {
			return NBGuess{}, errors.New("이미 했던 추리입니다")
		}
	}

	strike, ball := nbScore(g.Secrets[nbOther(side)], guess)
	result := NBGuess{Guess: guess, Strike: strike, Ball: ball}
	g.Guesses[side] = append(g.Guesses[side], result)
	if strike == NBDigits {
		g.Solved[side] = true
	}

	// 라운드는 second 의 추리로 끝난다
	if side == NBFirst {
		g.CurrentSide = NBSecond
		return result, nil
	}

	switch {
	case g.Solved[NBFirst] && g.Solved[NBSecond]:
		g.finish("", "both_solved")
	case g.Solved[NBFirst]:
		g.finish(NBFirst, "solved")
	case g.Solved[NBSecond]:
		g.finish(NBSecond, "solved")
	case g.Round >= NBMaxRounds:
		g.finish("", "max_rounds")
	default:
		g.Round++
		g.CurrentSide = NBFirst
	}
	return result, nil
}

// Forfeit loser 가 돌아오지 않아 상대의 몰수승으로 끝낸다 (setup·play 단계에서만)
func (g *NBGame) Forfeit(loser NBSide) bool {
	if g.Phase != NBPhaseSetup && g.Phase != NBPhasePlay {
		return false
	}
	g.finish(nbOther(loser), "forfeit")
	return true
}

func (g *NBGame) finish(winner NBSide, reason string) {
	g.Winner = winner
	g.EndReason = reason
	g.Phase = NBPhaseGameOver
	g.CurrentSide = ""
}

// Rounds 추리가 오간 라운드 수 (first 가 라운드를 여므로 first 의 추리 횟수와 같다)
func (g *NBGame) Rounds() int {
	return len(g.Guesses[NBFirst])
}

// nbResultLabel 추리 결과 한글 표기: "1스트라이크 1볼" / "아웃" / "정답"
func nbResultLabel(strike, ball int) string {
	switch {
	case strike == NBDigits:
		return "정답"
	case strike == 0 && ball == 0:
		return "아웃"
	case ball == 0:
		return fmt.Sprintf("%d스트라이크", strike)
	case strike == 0:
		return fmt.Sprintf("%d볼", ball)
	}
	return fmt.Sprintf("%d스트라이크 %d볼", strike, ball)
}
