package server

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// ==================== 숫자 야구 규칙 유닛 테스트 ====================

// newSetupNBGame 2인 입장 → setup 단계의 게임
func newSetupNBGame(t *testing.T) *NBGame {
	t.Helper()
	g := NewNBGame("test")
	side, err := g.AddPlayer("보리")
	if err != nil || side != NBFirst {
		t.Fatalf("첫 입장자 = %v (err=%v), want first", side, err)
	}
	side, err = g.AddPlayer("콩이")
	if err != nil || side != NBSecond {
		t.Fatalf("둘째 입장자 = %v (err=%v), want second", side, err)
	}
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	if g.Phase != NBPhaseSetup || g.Round != 1 || g.CurrentSide != NBFirst {
		t.Fatalf("시작 상태 = %v/%d/%v, want setup/1/first", g.Phase, g.Round, g.CurrentSide)
	}
	return g
}

// newPlayNBGame 두 비밀 숫자까지 정해 play 단계에 들어간 게임
func newPlayNBGame(t *testing.T, firstSecret, secondSecret string) *NBGame {
	t.Helper()
	g := newSetupNBGame(t)
	if err := g.SetSecret(NBFirst, firstSecret); err != nil {
		t.Fatalf("first 비밀 숫자 실패: %v", err)
	}
	if err := g.SetSecret(NBSecond, secondSecret); err != nil {
		t.Fatalf("second 비밀 숫자 실패: %v", err)
	}
	if g.Phase != NBPhasePlay || g.CurrentSide != NBFirst || g.Round != 1 {
		t.Fatalf("play 진입 상태 = %v/%v/%d, want play/first/1", g.Phase, g.CurrentSide, g.Round)
	}
	return g
}

func nbMustGuess(t *testing.T, g *NBGame, side NBSide, guess string) NBGuess {
	t.Helper()
	result, err := g.Guess(side, guess)
	if err != nil {
		t.Fatalf("%s 의 추리 %s 실패: %v", side, guess, err)
	}
	return result
}

func TestNBValidateNumber(t *testing.T) {
	for _, ok := range []string{"047", "123", "980", "012"} {
		if err := nbValidateNumber(ok); err != nil {
			t.Fatalf("%q 는 올바른 숫자인데 거부됨: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "12", "1234", "112", "12a", "1 2", "-12", "１２３", "가"} {
		if err := nbValidateNumber(bad); err == nil {
			t.Fatalf("%q 는 잘못된 숫자인데 통과함", bad)
		}
	}
	if len(nbAllNumbers) != 720 {
		t.Fatalf("규칙에 맞는 숫자 = %d개, want 720", len(nbAllNumbers))
	}
}

func TestNBScore(t *testing.T) {
	cases := []struct {
		secret, guess string
		strike, ball  int
		label         string
	}{
		{"047", "047", 3, 0, "정답"},
		{"047", "123", 0, 0, "아웃"},
		{"047", "740", 1, 2, "1스트라이크 2볼"},
		{"047", "470", 0, 3, "3볼"},
		{"047", "041", 2, 0, "2스트라이크"},
		{"047", "147", 2, 0, "2스트라이크"},
		{"047", "901", 0, 1, "1볼"},
		{"123", "135", 1, 1, "1스트라이크 1볼"},
	}
	for _, c := range cases {
		strike, ball := nbScore(c.secret, c.guess)
		if strike != c.strike || ball != c.ball {
			t.Fatalf("nbScore(%s, %s) = %d/%d, want %d/%d", c.secret, c.guess, strike, ball, c.strike, c.ball)
		}
		if got := nbResultLabel(strike, ball); got != c.label {
			t.Fatalf("nbResultLabel(%d, %d) = %q, want %q", strike, ball, got, c.label)
		}
	}
}

// TestNBGuessMessageJosa 숫자 뒤 조사가 받침에 맞게 붙는지 (삼을 · 이를 · 영을)
func TestNBGuessMessageJosa(t *testing.T) {
	cases := map[string]string{
		"123": "보리님이 123을 추리했습니다. 아웃",
		"452": "보리님이 452를 추리했습니다. 아웃",
		"120": "보리님이 120을 추리했습니다. 아웃",
		"019": "보리님이 019를 추리했습니다. 아웃",
	}
	for guess, want := range cases {
		got := josaf("%s님이 %s을(를) 추리했습니다. %s", "보리", guess, nbResultLabel(0, 0))
		if got != want {
			t.Fatalf("추리 문구 = %q, want %q", got, want)
		}
	}
}

// TestNBSetup 비밀 숫자는 순서 없이 한 번씩, 둘 다 정해야 play
func TestNBSetup(t *testing.T) {
	g := newSetupNBGame(t)

	if _, err := g.Guess(NBFirst, "123"); err == nil {
		t.Fatal("setup 단계의 추리가 통과했다")
	}
	if err := g.SetSecret(NBSecond, "112"); err == nil {
		t.Fatal("같은 숫자가 겹친 비밀 숫자가 통과했다")
	}
	if len(g.Secrets) != 0 {
		t.Fatalf("거부된 비밀 숫자가 저장됨: %v", g.Secrets)
	}

	// 후공이 먼저 정해도 된다
	if err := g.SetSecret(NBSecond, "384"); err != nil {
		t.Fatalf("second 비밀 숫자 실패: %v", err)
	}
	if g.Phase != NBPhaseSetup {
		t.Fatalf("한 사람만 정했는데 phase = %v", g.Phase)
	}
	if err := g.SetSecret(NBSecond, "385"); err == nil {
		t.Fatal("비밀 숫자를 두 번 정할 수 있다")
	}
	if g.Secrets[NBSecond] != "384" {
		t.Fatalf("비밀 숫자가 바뀜: %v", g.Secrets[NBSecond])
	}

	if err := g.SetSecret(NBFirst, "047"); err != nil {
		t.Fatalf("first 비밀 숫자 실패: %v", err)
	}
	if g.Phase != NBPhasePlay || g.CurrentSide != NBFirst {
		t.Fatalf("둘 다 정한 뒤 = %v/%v, want play/first", g.Phase, g.CurrentSide)
	}
	if err := g.SetSecret(NBFirst, "048"); err == nil {
		t.Fatal("play 단계에서 비밀 숫자를 바꿀 수 있다")
	}
}

// TestNBGuessErrors 추리 검증: 차례·형식·중복. 거부된 추리는 상태를 바꾸지 않는다.
func TestNBGuessErrors(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")

	if _, err := g.Guess(NBSecond, "123"); err == nil {
		t.Fatal("후공이 먼저 추리했는데 에러가 없다")
	}
	for _, bad := range []string{"12", "1234", "112", "1a3"} {
		if _, err := g.Guess(NBFirst, bad); err == nil {
			t.Fatalf("잘못된 추리 %q 가 통과했다", bad)
		}
	}
	if len(g.Guesses[NBFirst]) != 0 || g.CurrentSide != NBFirst {
		t.Fatalf("거부된 추리가 반영됨: %v / %v", g.Guesses[NBFirst], g.CurrentSide)
	}

	result := nbMustGuess(t, g, NBFirst, "348")
	if result.Strike != 1 || result.Ball != 2 {
		t.Fatalf("348 vs 384 = %d/%d, want 1/2", result.Strike, result.Ball)
	}
	if g.CurrentSide != NBSecond || g.Round != 1 {
		t.Fatalf("first 추리 뒤 = %v/%d, want second/1", g.CurrentSide, g.Round)
	}
	if _, err := g.Guess(NBFirst, "349"); err == nil {
		t.Fatal("first 가 연달아 추리했는데 에러가 없다")
	}

	nbMustGuess(t, g, NBSecond, "123")
	if g.CurrentSide != NBFirst || g.Round != 2 {
		t.Fatalf("라운드 넘김 = %v/%d, want first/2", g.CurrentSide, g.Round)
	}

	// 이미 했던 추리는 거부. 상대가 했던 숫자는 내가 해도 된다.
	if _, err := g.Guess(NBFirst, "348"); err == nil {
		t.Fatal("이미 했던 추리가 통과했다")
	}
	if len(g.Guesses[NBFirst]) != 1 || g.CurrentSide != NBFirst || g.Round != 2 {
		t.Fatalf("거부된 중복 추리가 반영됨: %v / %v / %d", g.Guesses[NBFirst], g.CurrentSide, g.Round)
	}
	nbMustGuess(t, g, NBFirst, "123")
}

// TestNBFirstSolvesThenSecondMisses 선공이 맞혀도 후공의 추리까지 받은 뒤에 끝난다
func TestNBFirstSolvesThenSecondMisses(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")

	result := nbMustGuess(t, g, NBFirst, "384")
	if result.Strike != 3 {
		t.Fatalf("정답 추리 strike = %d", result.Strike)
	}
	if g.Phase != NBPhasePlay {
		t.Fatalf("선공이 맞힌 직후 phase = %v, want play (후공의 추리를 기다려야 함)", g.Phase)
	}
	if !g.Solved[NBFirst] || g.Solved[NBSecond] || g.CurrentSide != NBSecond || g.Winner != "" {
		t.Fatalf("대기 상태 이상: solved=%v current=%v winner=%q", g.Solved, g.CurrentSide, g.Winner)
	}

	nbMustGuess(t, g, NBSecond, "123")
	if g.Phase != NBPhaseGameOver || g.Winner != NBFirst || g.EndReason != "solved" {
		t.Fatalf("결과 = %v/%q/%q, want game_over/first/solved", g.Phase, g.Winner, g.EndReason)
	}
	if g.CurrentSide != "" || g.Rounds() != 1 {
		t.Fatalf("종료 후 current=%q rounds=%d, want \"\"/1", g.CurrentSide, g.Rounds())
	}
	if _, err := g.Guess(NBFirst, "125"); err == nil {
		t.Fatal("종료 후 추리가 통과했다")
	}
}

// TestNBBothSolveSameRound 같은 라운드에 둘 다 맞히면 무승부
func TestNBBothSolveSameRound(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")
	nbMustGuess(t, g, NBFirst, "123")
	nbMustGuess(t, g, NBSecond, "123")

	nbMustGuess(t, g, NBFirst, "384")
	nbMustGuess(t, g, NBSecond, "047")
	if g.Phase != NBPhaseGameOver || g.Winner != "" || g.EndReason != "both_solved" {
		t.Fatalf("결과 = %v/%q/%q, want game_over/무승부/both_solved", g.Phase, g.Winner, g.EndReason)
	}
	if g.Rounds() != 2 {
		t.Fatalf("rounds = %d, want 2", g.Rounds())
	}
}

// TestNBSecondSolves 후공만 맞히면 그 자리에서 후공 승리
func TestNBSecondSolves(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")
	nbMustGuess(t, g, NBFirst, "123")
	nbMustGuess(t, g, NBSecond, "047")
	if g.Phase != NBPhaseGameOver || g.Winner != NBSecond || g.EndReason != "solved" {
		t.Fatalf("결과 = %v/%q/%q, want game_over/second/solved", g.Phase, g.Winner, g.EndReason)
	}
}

// TestNBMaxRounds 12라운드까지 아무도 못 맞히면 무승부
func TestNBMaxRounds(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")

	// 두 비밀 숫자와 겹치지 않는 추리 12개
	misses := []string{"123", "124", "125", "126", "129", "132", "135", "136", "139", "152", "153", "156"}
	if len(misses) != NBMaxRounds {
		t.Fatalf("준비한 추리 %d개, want %d", len(misses), NBMaxRounds)
	}
	for i, guess := range misses {
		if g.Round != i+1 {
			t.Fatalf("%d번째 라운드인데 round = %d", i+1, g.Round)
		}
		nbMustGuess(t, g, NBFirst, guess)
		if g.Phase != NBPhasePlay {
			t.Fatalf("%d라운드 선공 추리 뒤 phase = %v", i+1, g.Phase)
		}
		nbMustGuess(t, g, NBSecond, guess)
	}
	if g.Phase != NBPhaseGameOver || g.Winner != "" || g.EndReason != "max_rounds" {
		t.Fatalf("결과 = %v/%q/%q, want game_over/무승부/max_rounds", g.Phase, g.Winner, g.EndReason)
	}
	if g.Rounds() != NBMaxRounds {
		t.Fatalf("rounds = %d, want %d", g.Rounds(), NBMaxRounds)
	}
}

// TestNBSolveInLastRound 마지막 라운드에 맞히면 무승부가 아니라 승리
func TestNBSolveInLastRound(t *testing.T) {
	g := newPlayNBGame(t, "047", "384")
	misses := []string{"123", "124", "125", "126", "129", "132", "135", "136", "139", "152", "153"}
	for _, guess := range misses {
		nbMustGuess(t, g, NBFirst, guess)
		nbMustGuess(t, g, NBSecond, guess)
	}
	nbMustGuess(t, g, NBFirst, "156")
	nbMustGuess(t, g, NBSecond, "047")
	if g.Winner != NBSecond || g.EndReason != "solved" {
		t.Fatalf("결과 = %q/%q, want second/solved", g.Winner, g.EndReason)
	}
}

// TestNBForfeit setup·play 어느 단계든 몰수로 끝낼 수 있고, 끝난 판은 다시 몰수되지 않는다
func TestNBForfeit(t *testing.T) {
	g := newSetupNBGame(t)
	if err := g.SetSecret(NBFirst, "047"); err != nil {
		t.Fatalf("비밀 숫자 실패: %v", err)
	}
	if !g.Forfeit(NBSecond) {
		t.Fatal("setup 단계 몰수가 거부됨")
	}
	if g.Winner != NBFirst || g.EndReason != "forfeit" || g.Phase != NBPhaseGameOver {
		t.Fatalf("결과 = %q/%q/%v, want first/forfeit/game_over", g.Winner, g.EndReason, g.Phase)
	}
	if g.Rounds() != 0 {
		t.Fatalf("rounds = %d, want 0", g.Rounds())
	}
	if g.Forfeit(NBFirst) {
		t.Fatal("끝난 판이 다시 몰수 처리됨")
	}

	g = newPlayNBGame(t, "047", "384")
	nbMustGuess(t, g, NBFirst, "123")
	if !g.Forfeit(NBFirst) || g.Winner != NBSecond {
		t.Fatalf("play 단계 몰수 결과 = %q, want second", g.Winner)
	}
}

// TestNBStateMasking 스냅샷에 상대의 비밀 숫자가 없고, 내 것은 정하기 전에 키 자체가 없다
func TestNBStateMasking(t *testing.T) {
	g := newSetupNBGame(t)

	raw, _ := json.Marshal(buildNBState(g, NBFirst, true))
	if strings.Contains(string(raw), "yourSecret") {
		t.Fatalf("비밀 숫자를 정하기 전인데 yourSecret 키가 있다: %s", raw)
	}
	if !strings.Contains(string(raw), `"yourGuesses":[]`) || !strings.Contains(string(raw), `"opponentGuesses":[]`) {
		t.Fatalf("빈 기록이 배열이 아니다: %s", raw)
	}

	g.SetSecret(NBFirst, "905")
	g.SetSecret(NBSecond, "384")
	nbMustGuess(t, g, NBFirst, "123")
	nbMustGuess(t, g, NBSecond, "456")
	nbMustGuess(t, g, NBFirst, "384") // 선공이 맞히고 후공을 기다리는 상태

	first := buildNBState(g, NBFirst, true)
	second := buildNBState(g, NBSecond, true)
	if first.YourSecret == nil || *first.YourSecret != "905" || second.YourSecret == nil || *second.YourSecret != "384" {
		t.Fatalf("내 비밀 숫자가 잘못 실림: %v / %v", first.YourSecret, second.YourSecret)
	}
	if !first.YouSolved || first.OpponentSolved || second.YouSolved || !second.OpponentSolved {
		t.Fatalf("solved 표시 이상: first=%v/%v second=%v/%v",
			first.YouSolved, first.OpponentSolved, second.YouSolved, second.OpponentSolved)
	}
	if len(first.YourGuesses) != 2 || len(first.OpponentGuesses) != 1 ||
		len(second.YourGuesses) != 1 || len(second.OpponentGuesses) != 2 {
		t.Fatalf("기록 길이 이상: first=%d/%d second=%d/%d",
			len(first.YourGuesses), len(first.OpponentGuesses), len(second.YourGuesses), len(second.OpponentGuesses))
	}

	// 후공의 스냅샷에는 선공의 비밀 숫자 905 가 어디에도 없어야 한다
	raw, _ = json.Marshal(second)
	if strings.Contains(string(raw), "905") {
		t.Fatalf("후공 스냅샷에 선공의 비밀 숫자가 실렸다: %s", raw)
	}
	// 스냅샷의 기록을 고쳐도 게임 상태는 그대로여야 한다 (사본을 싣는다)
	first.YourGuesses[0].Guess = "999"
	if g.Guesses[NBFirst][0].Guess != "123" {
		t.Fatal("스냅샷이 게임의 기록 슬라이스를 그대로 가리킨다")
	}
}

// ==================== 봇 ====================

// TestNBBotCandidates 후보는 과거 결과와 모순되지 않는 숫자뿐이고 정답은 늘 남는다
func TestNBBotCandidates(t *testing.T) {
	if got := len(nbCandidates(nil)); got != 720 {
		t.Fatalf("기록이 없을 때 후보 = %d, want 720", got)
	}

	secret := "384"
	history := []NBGuess{}
	for _, guess := range []string{"123", "456", "780", "348"} {
		strike, ball := nbScore(secret, guess)
		history = append(history, NBGuess{Guess: guess, Strike: strike, Ball: ball})

		candidates := nbCandidates(history)
		found := false
		for _, c := range candidates {
			if c == secret {
				found = true
			}
			for _, h := range history {
				if c == h.Guess {
					t.Fatalf("이미 한 추리 %s 가 후보에 남았다", c)
				}
				if s, b := nbScore(c, h.Guess); s != h.Strike || b != h.Ball {
					t.Fatalf("후보 %s 가 기록 %v 와 모순된다", c, h)
				}
			}
		}
		if !found {
			t.Fatalf("정답 %s 가 후보에서 빠졌다 (기록 %v)", secret, history)
		}
	}

	// 서로 모순인 기록이면 후보가 없다. 그래도 아직 안 해 본 올바른 숫자를 낸다.
	broken := []NBGuess{{Guess: "123", Strike: 3, Ball: 0}, {Guess: "456", Strike: 3, Ball: 0}}
	if got := len(nbCandidates(broken)); got != 0 {
		t.Fatalf("모순 기록의 후보 = %d, want 0", got)
	}
	guess, ok := nbPickGuess(rand.New(rand.NewSource(1)), broken)
	if !ok || nbValidateNumber(guess) != nil || guess == "123" || guess == "456" {
		t.Fatalf("모순 기록에서 고른 추리 = %q (ok=%v)", guess, ok)
	}
}

// nbDecider 스냅샷 메시지를 보고 응답을 정하는 쪽 (연습봇 brain 과 같은 모양)
type nbDecider func(NBMessage) *NBMessage

// nbRandomDecider 결과를 전혀 보지 않고 아직 안 한 숫자를 아무거나 추리하는 비교용 봇
func nbRandomDecider(rng *rand.Rand) nbDecider {
	return func(msg NBMessage) *NBMessage {
		state, ok := botPayloadAs[nbBotState](msg.Payload)
		if !ok {
			return nil
		}
		if state.Phase == string(NBPhaseSetup) {
			if state.YouReady {
				return nil
			}
			return &NBMessage{Type: NBMsgSetSecret, Payload: NBSetSecretPayload{Secret: nbRandomNumber(rng)}}
		}
		if state.CurrentSide != state.YourSide {
			return nil
		}
		tried := map[string]bool{}
		for _, g := range state.YourGuesses {
			tried[g.Guess] = true
		}
		for {
			guess := nbRandomNumber(rng)
			if !tried[guess] {
				return &NBMessage{Type: NBMsgGuess, Payload: NBGuessPayload{Guess: guess}}
			}
		}
	}
}

// nbSimulate 허브 없이 한 판을 끝까지 돌린다. 각 자리는 자기 스냅샷(buildNBState)만 본다.
// 거부되는 행동이 하나라도 나오거나 판이 멈추면 실패다.
func nbSimulate(t *testing.T, deciders map[NBSide]nbDecider) *NBGame {
	t.Helper()
	g := NewNBGame("sim")
	g.AddPlayer("선공봇")
	g.AddPlayer("후공봇")
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}

	for step := 0; step < 4*NBMaxRounds; step++ {
		if g.Phase == NBPhaseGameOver {
			return g
		}
		acted := false
		for _, side := range nbSides {
			if g.Phase == NBPhaseGameOver {
				break
			}
			reply := deciders[side](NBMessage{Type: NBMsgGameState, Payload: buildNBState(g, side, true)})
			if reply == nil {
				continue
			}
			acted = true
			switch reply.Type {
			case NBMsgSetSecret:
				if err := g.SetSecret(side, reply.Payload.(NBSetSecretPayload).Secret); err != nil {
					t.Fatalf("%s 의 비밀 숫자가 거부됨: %v", side, err)
				}
			case NBMsgGuess:
				if _, err := g.Guess(side, reply.Payload.(NBGuessPayload).Guess); err != nil {
					t.Fatalf("%s 의 추리가 거부됨: %v", side, err)
				}
			default:
				t.Fatalf("봇이 알 수 없는 메시지를 보냄: %v", reply.Type)
			}
		}
		if !acted {
			t.Fatalf("아무도 움직이지 않아 판이 멈췄다 (phase=%v round=%d current=%v)", g.Phase, g.Round, g.CurrentSide)
		}
	}
	if g.Phase != NBPhaseGameOver {
		t.Fatalf("판이 끝나지 않았다 (phase=%v round=%d)", g.Phase, g.Round)
	}
	return g
}

// TestNBBotSoloSolve 상대 없이 혼자 풀 때 정답까지 걸리는 추리 횟수 (봇 품질의 기준 숫자)
func TestNBBotSoloSolve(t *testing.T) {
	const trials = 2000
	rng := rand.New(rand.NewSource(7))

	total, worst := 0, 0
	dist := map[int]int{}
	for i := 0; i < trials; i++ {
		secret := nbRandomNumber(rng)
		history := []NBGuess{}
		for {
			guess, ok := nbPickGuess(rng, history)
			if !ok {
				t.Fatalf("봇이 추리를 내지 못함 (기록 %v)", history)
			}
			strike, ball := nbScore(secret, guess)
			history = append(history, NBGuess{Guess: guess, Strike: strike, Ball: ball})
			if strike == NBDigits {
				break
			}
			if len(history) > 30 {
				t.Fatalf("봇이 30번 안에 %s 를 못 맞힘", secret)
			}
		}
		total += len(history)
		dist[len(history)]++
		if len(history) > worst {
			worst = len(history)
		}
	}

	avg := float64(total) / trials
	t.Logf("혼자 풀기 %d회: 정답까지 평균 %.2f회, 최대 %d회, 분포 %v", trials, avg, worst, dist)
	if avg < 4 || avg > 7 {
		t.Fatalf("정답까지 평균 추리 횟수 = %.2f, want 4~7", avg)
	}
	if worst > NBMaxRounds {
		t.Fatalf("최악의 경우 %d회, %d라운드 안에 못 맞히는 판이 생긴다", worst, NBMaxRounds)
	}
}

// TestNBBotSelfPlay 연습봇끼리 200판: 전부 완주하고 자리에 따른 쏠림이 없어야 한다
func TestNBBotSelfPlay(t *testing.T) {
	const games = 200
	rng := rand.New(rand.NewSource(20261222))

	wins := map[NBSide]int{}
	reasons := map[string]int{}
	rounds, solves, solveGuesses := 0, 0, 0
	for i := 0; i < games; i++ {
		g := nbSimulate(t, map[NBSide]nbDecider{
			NBFirst:  newNBBrain(rand.New(rand.NewSource(rng.Int63()))).decide,
			NBSecond: newNBBrain(rand.New(rand.NewSource(rng.Int63()))).decide,
		})
		wins[g.Winner]++
		reasons[g.EndReason]++
		rounds += g.Rounds()
		for _, side := range nbSides {
			if g.Solved[side] {
				solves++
				solveGuesses += len(g.Guesses[side])
			}
		}
	}

	t.Logf("봇 대 봇 %d판: 완주 %d판, 평균 %.2f라운드, 맞힌 쪽의 평균 추리 %.2f회",
		games, games, float64(rounds)/games, float64(solveGuesses)/float64(solves))
	t.Logf("선공 승 %d, 후공 승 %d, 무승부 %d (사유 %v)", wins[NBFirst], wins[NBSecond], wins[""], reasons)

	if reasons["max_rounds"] != 0 {
		t.Fatalf("봇끼리 %d판이 라운드 소진으로 끝났다", reasons["max_rounds"])
	}
	// 같은 라운드 판정이라 선공·후공 승수는 비슷해야 한다
	diff := wins[NBFirst] - wins[NBSecond]
	if diff < 0 {
		diff = -diff
	}
	if diff > games/4 {
		t.Fatalf("자리에 따라 쏠림: 선공 %d승, 후공 %d승", wins[NBFirst], wins[NBSecond])
	}
}

// TestNBBotBeatsRandom 결과를 안 보고 찍는 봇을 상대로 연습봇이 거의 다 이겨야 한다 (자리를 바꿔 100판씩)
func TestNBBotBeatsRandom(t *testing.T) {
	const games = 200
	rng := rand.New(rand.NewSource(99))

	botWins, randomWins, draws := 0, 0, 0
	reasons := map[string]int{}
	for i := 0; i < games; i++ {
		botSide := NBFirst
		if i%2 == 1 {
			botSide = NBSecond
		}
		g := nbSimulate(t, map[NBSide]nbDecider{
			botSide:          newNBBrain(rand.New(rand.NewSource(rng.Int63()))).decide,
			nbOther(botSide): nbRandomDecider(rand.New(rand.NewSource(rng.Int63()))),
		})
		reasons[g.EndReason]++
		switch g.Winner {
		case botSide:
			botWins++
		case "":
			draws++
		default:
			randomWins++
		}
	}

	t.Logf("연습봇 대 무작위 추리 봇 %d판: 연습봇 승 %d (%.1f%%), 무작위 승 %d, 무승부 %d (사유 %v)",
		games, botWins, 100*float64(botWins)/games, randomWins, draws, reasons)
	if botWins < games*9/10 {
		t.Fatalf("연습봇이 무작위 봇에게 %d/%d 만 이겼다", botWins, games)
	}
}
