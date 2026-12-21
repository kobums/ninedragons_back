package server

import (
	"math/rand"
	"reflect"
	"testing"
)

// ==================== 사목 규칙 유닛 테스트 ====================

// newStartedSMGame 2인 입장 → 플레이 시작 상태의 게임
func newStartedSMGame(t *testing.T) *SMGame {
	t.Helper()
	g := NewSMGame("test")
	color, err := g.AddPlayer("빨강돌")
	if err != nil || color != SMRed {
		t.Fatalf("첫 입장자 = %v (err=%v), want red", color, err)
	}
	color, err = g.AddPlayer("노랑돌")
	if err != nil || color != SMYellow {
		t.Fatalf("둘째 입장자 = %v (err=%v), want yellow", color, err)
	}
	if _, err := g.AddPlayer("셋째"); err == nil {
		t.Fatal("셋째 입장인데 에러가 없다")
	}
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	if g.CurrentColor != SMRed {
		t.Fatalf("선공 = %v, want red", g.CurrentColor)
	}
	return g
}

// smPlayAll 빨강·노랑 교대로 줄에 떨어뜨린다 (빨강부터). 전부 성공해야 한다.
func smPlayAll(t *testing.T, g *SMGame, cols []int) {
	t.Helper()
	color := SMRed
	for i, col := range cols {
		if err := g.Drop(color, col); err != nil {
			t.Fatalf("%d번째 수 (줄 %d) 실패: %v", i, col, err)
		}
		color = smOther(color)
	}
}

// assertSMWin 빨강 승리·사목 완성·이어진 줄 검증
func assertSMWin(t *testing.T, g *SMGame, wantLine []SMCell) {
	t.Helper()
	if g.Phase != SMPhaseGameOver {
		t.Fatalf("phase = %v, want game_over", g.Phase)
	}
	if g.Winner != SMRed || g.EndReason != "four" {
		t.Fatalf("winner=%v reason=%v, want red/four", g.Winner, g.EndReason)
	}
	if g.CurrentColor != "" {
		t.Fatalf("종료 후 currentColor = %v, want 빈 값", g.CurrentColor)
	}
	if !reflect.DeepEqual(g.WinLine, wantLine) {
		t.Fatalf("이어진 줄 = %v, want %v", g.WinLine, wantLine)
	}
	if cols := g.LegalCols(); cols == nil || len(cols) != 0 {
		t.Fatalf("종료 후 legalCols = %v, want 빈 슬라이스", cols)
	}
}

// TestSMDropGravity 돌은 고른 줄의 가장 아래 빈칸에 쌓인다
func TestSMDropGravity(t *testing.T) {
	g := newStartedSMGame(t)
	smPlayAll(t, g, []int{3, 3, 3, 0})

	want := map[SMCell]int{{5, 3}: 1, {4, 3}: 2, {3, 3}: 1, {5, 0}: 2}
	for r := 0; r < SMRows; r++ {
		for c := 0; c < SMCols; c++ {
			if g.Board[r][c] != want[SMCell{r, c}] {
				t.Fatalf("(%d,%d) = %d, want %d", r, c, g.Board[r][c], want[SMCell{r, c}])
			}
		}
	}
	if g.LastMove == nil || *g.LastMove != (SMCell{5, 0}) {
		t.Fatalf("lastMove = %v, want (5,0)", g.LastMove)
	}
	if g.MoveCount != 4 || g.CurrentColor != SMRed {
		t.Fatalf("moveCount=%d current=%v, want 4/red", g.MoveCount, g.CurrentColor)
	}
}

func TestSMWinHorizontal(t *testing.T) {
	g := newStartedSMGame(t)
	// 빨강 바닥 0~3, 노랑은 같은 줄 위에 얹는다
	smPlayAll(t, g, []int{0, 0, 1, 1, 2, 2, 3})
	assertSMWin(t, g, []SMCell{{5, 0}, {5, 1}, {5, 2}, {5, 3}})
}

func TestSMWinVertical(t *testing.T) {
	g := newStartedSMGame(t)
	smPlayAll(t, g, []int{2, 6, 2, 6, 2, 6, 2})
	assertSMWin(t, g, []SMCell{{2, 2}, {3, 2}, {4, 2}, {5, 2}})
}

// TestSMWinDiagonal 오른쪽 아래로 내려가는 대각선 (row+1, col+1)
func TestSMWinDiagonal(t *testing.T) {
	g := newStartedSMGame(t)
	// 빨강: (5,3) (4,2) (3,1) (2,0)
	smPlayAll(t, g, []int{3, 2, 2, 1, 1, 0, 1, 0, 0, 6, 0})
	assertSMWin(t, g, []SMCell{{2, 0}, {3, 1}, {4, 2}, {5, 3}})
}

// TestSMWinAntiDiagonal 왼쪽 아래로 내려가는 대각선 (row+1, col-1)
func TestSMWinAntiDiagonal(t *testing.T) {
	g := newStartedSMGame(t)
	// 빨강: (5,0) (4,1) (3,2) (2,3)
	smPlayAll(t, g, []int{0, 1, 1, 2, 2, 3, 2, 3, 3, 6, 3})
	assertSMWin(t, g, []SMCell{{2, 3}, {3, 2}, {4, 1}, {5, 0}})
}

// TestSMWinFiveInRow 가운데를 채워 다섯이 이어져도 승리이고 연속 전체를 돌려준다
func TestSMWinFiveInRow(t *testing.T) {
	g := newStartedSMGame(t)
	// 빨강 바닥 0,1 / 3,4 를 깔고 마지막에 2 를 채운다
	smPlayAll(t, g, []int{0, 0, 1, 1, 3, 3, 4, 4, 2})
	assertSMWin(t, g, []SMCell{{5, 0}, {5, 1}, {5, 2}, {5, 3}, {5, 4}})
}

// TestSMYellowWins 후공(노랑)도 같은 판정으로 이긴다
func TestSMYellowWins(t *testing.T) {
	g := newStartedSMGame(t)
	smPlayAll(t, g, []int{0, 6, 1, 6, 0, 6, 1, 6})
	if g.Phase != SMPhaseGameOver || g.Winner != SMYellow || g.EndReason != "four" {
		t.Fatalf("phase=%v winner=%v reason=%v, want game_over/yellow/four", g.Phase, g.Winner, g.EndReason)
	}
	want := []SMCell{{2, 6}, {3, 6}, {4, 6}, {5, 6}}
	if !reflect.DeepEqual(g.WinLine, want) {
		t.Fatalf("이어진 줄 = %v, want %v", g.WinLine, want)
	}
}

// smDrawTarget 어느 방향으로도 연속이 2를 넘지 않는 주기 4 무늬. 빨강 21, 노랑 21.
func smDrawTarget() SMBoard {
	var target SMBoard
	for r := 0; r < SMRows; r++ {
		for c := 0; c < SMCols; c++ {
			if (c+2*(r%2))%4 < 2 {
				target[r][c] = 1
			} else {
				target[r][c] = 2
			}
		}
	}
	return target
}

// TestSMDraw 42칸을 넷 없이 다 채우면 무승부
func TestSMDraw(t *testing.T) {
	g := newStartedSMGame(t)
	target := smDrawTarget()

	// 최종 배치의 부분집합에는 넷이 있을 수 없으므로, 차례 색과 맞는 칸이
	// 다음에 놓일 줄을 골라 가며 채우면 된다.
	color := SMRed
	for move := 0; move < SMMaxMoves; move++ {
		played := false
		for col := 0; col < SMCols; col++ {
			row := smDropRow(&g.Board, col)
			if row < 0 || target[row][col] != smStone(color) {
				continue
			}
			if err := g.Drop(color, col); err != nil {
				t.Fatalf("%d번째 수 (줄 %d) 실패: %v", move, col, err)
			}
			played = true
			break
		}
		if !played {
			t.Fatalf("%d번째 수: %v 이 둘 수 있는 줄이 무늬에 없다", move, color)
		}
		if move < SMMaxMoves-1 && g.Phase != SMPhasePlay {
			t.Fatalf("%d번째 수에서 일찍 끝났다: winner=%q reason=%q", move, g.Winner, g.EndReason)
		}
		color = smOther(color)
	}

	if g.Phase != SMPhaseGameOver {
		t.Fatalf("phase = %v, want game_over", g.Phase)
	}
	if g.Winner != "" || g.EndReason != "draw" {
		t.Fatalf("winner=%q reason=%q, want 무승부/draw", g.Winner, g.EndReason)
	}
	if g.MoveCount != SMMaxMoves {
		t.Fatalf("moveCount = %d, want %d", g.MoveCount, SMMaxMoves)
	}
	if g.WinLine == nil || len(g.WinLine) != 0 {
		t.Fatalf("무승부 이어진 줄 = %v, want 빈 슬라이스", g.WinLine)
	}
	if g.CurrentColor != "" {
		t.Fatalf("종료 후 currentColor = %v, want 빈 값", g.CurrentColor)
	}
	if cols := g.LegalCols(); cols == nil || len(cols) != 0 {
		t.Fatalf("종료 후 legalCols = %v, want 빈 슬라이스", cols)
	}
}

// TestSMDropErrors 거부 경로: 차례 아님·판 밖·가득 찬 줄·종료 후. 거부된 수는 상태를 바꾸지 않는다.
func TestSMDropErrors(t *testing.T) {
	g := newStartedSMGame(t)

	if err := g.Drop(SMYellow, 3); err == nil {
		t.Fatal("노랑이 선공으로 두는데 에러가 없다")
	}
	if err := g.Drop(SMRed, -1); err == nil {
		t.Fatal("판 밖 줄인데 에러가 없다")
	}
	if err := g.Drop(SMRed, SMCols); err == nil {
		t.Fatal("판 밖 줄인데 에러가 없다")
	}
	if g.MoveCount != 0 || g.LastMove != nil || g.CurrentColor != SMRed {
		t.Fatalf("거부된 수가 반영됨: moveCount=%d lastMove=%v current=%v", g.MoveCount, g.LastMove, g.CurrentColor)
	}

	// 0번 줄을 번갈아 가득 채운다 (세로로 같은 색이 이어지지 않는다)
	smPlayAll(t, g, []int{0, 0, 0, 0, 0, 0})
	before := g.Board
	if err := g.Drop(SMRed, 0); err == nil {
		t.Fatal("가득 찬 줄인데 에러가 없다")
	}
	if g.Board != before || g.MoveCount != 6 || g.CurrentColor != SMRed {
		t.Fatalf("가득 찬 줄 거부 뒤 상태가 바뀌었다: moveCount=%d current=%v", g.MoveCount, g.CurrentColor)
	}

	// 빨강이 바닥 2~5 로 이긴 뒤에는 누구도 둘 수 없다
	smPlayAll(t, g, []int{2, 2, 3, 3, 4, 4, 5})
	if g.Phase != SMPhaseGameOver || g.Winner != SMRed {
		t.Fatalf("phase=%v winner=%v, want game_over/red", g.Phase, g.Winner)
	}
	for _, color := range []SMColor{SMRed, SMYellow} {
		if err := g.Drop(color, 5); err == nil {
			t.Fatalf("종료 후 %v 가 두는데 에러가 없다", color)
		}
	}
	if g.MoveCount != 13 {
		t.Fatalf("moveCount = %d, want 13 (종료 후 수가 반영됨)", g.MoveCount)
	}
}

// TestSMLegalCols 둘 수 있는 줄: 오름차순, 가득 찬 줄 제외, 시작 전·종료 후는 빈 슬라이스
func TestSMLegalCols(t *testing.T) {
	lobby := NewSMGame("lobby")
	if cols := lobby.LegalCols(); cols == nil || len(cols) != 0 {
		t.Fatalf("시작 전 legalCols = %v, want 빈 슬라이스", cols)
	}

	g := newStartedSMGame(t)
	if cols := g.LegalCols(); !reflect.DeepEqual(cols, []int{0, 1, 2, 3, 4, 5, 6}) {
		t.Fatalf("시작 legalCols = %v, want 0~6", cols)
	}

	smPlayAll(t, g, []int{0, 0, 0, 0, 0, 0, 6, 6, 6, 6, 6, 6})
	if cols := g.LegalCols(); !reflect.DeepEqual(cols, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("양 끝 줄을 채운 뒤 legalCols = %v, want 1~5", cols)
	}
	if smDropRow(&g.Board, 0) != -1 || smDropRow(&g.Board, 1) != SMRows-1 {
		t.Fatalf("smDropRow: 줄 0 = %d (want -1), 줄 1 = %d (want %d)",
			smDropRow(&g.Board, 0), smDropRow(&g.Board, 1), SMRows-1)
	}
	if smDropRow(&g.Board, -1) != -1 || smDropRow(&g.Board, SMCols) != -1 {
		t.Fatal("판 밖 줄의 smDropRow 는 -1 이어야 한다")
	}
}

// ==================== 봇 유닛 테스트 ====================

// smBoardFromCols 빨강부터 교대로 떨어뜨린 판 (승패 판정 없이 돌만 쌓는다)
func smBoardFromCols(t *testing.T, cols []int) SMBoard {
	t.Helper()
	var board SMBoard
	stone := 1
	for i, col := range cols {
		row := smDropRow(&board, col)
		if row < 0 {
			t.Fatalf("%d번째 수: 줄 %d 이 가득 찼다", i, col)
		}
		board[row][col] = stone
		stone = 3 - stone
	}
	return board
}

// TestSMHasFourMatchesWinLine 탐색용 판정(smHasFour)이 서버 판정(smWinLine)과 항상 같다
func TestSMHasFourMatchesWinLine(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	checked := 0
	for game := 0; game < 300; game++ {
		var board SMBoard
		stone := 1
		for {
			legal := smLegalCols(&board)
			if len(legal) == 0 {
				break
			}
			col := legal[rng.Intn(len(legal))]
			row := smDropRow(&board, col)
			board[row][col] = stone
			checked++

			won := smWinLine(&board, row, col) != nil
			if smHasFour(&board, row, col) != won {
				t.Fatalf("판정 불일치 (%d,%d): smHasFour=%v smWinLine=%v\n%v",
					row, col, smHasFour(&board, row, col), won, board)
			}
			if won {
				break
			}
			stone = 3 - stone
		}
	}
	if checked < 2000 {
		t.Fatalf("검사한 수가 너무 적다: %d", checked)
	}
}

// TestSMBotTactics 우선순위: 바로 이기는 수 > 막기 > 내주는 줄 피하기
func TestSMBotTactics(t *testing.T) {
	for seed := int64(0); seed < 20; seed++ {
		brain := newSMBrain(rand.New(rand.NewSource(seed)))

		// 빨강 바닥 0,1,2 → 빨강 차례면 3 으로 이긴다
		board := smBoardFromCols(t, []int{0, 0, 1, 1, 2, 2})
		if col := brain.chooseCol(&board, 1); col != 3 {
			t.Fatalf("seed %d: 바로 이기는 수 = %d, want 3", seed, col)
		}

		// 같은 꼴에서 노랑 차례면 3 을 막는다
		board = smBoardFromCols(t, []int{0, 6, 1, 6, 2})
		if col := brain.chooseCol(&board, 2); col != 3 {
			t.Fatalf("seed %d: 막는 수 = %d, want 3", seed, col)
		}

		// 이기는 수와 막는 수가 함께 있으면 이기는 수가 먼저다
		// 빨강 세로 줄 0 에 셋, 노랑 세로 줄 6 에 셋, 빨강 차례
		board = smBoardFromCols(t, []int{0, 6, 0, 6, 0, 6})
		if col := brain.chooseCol(&board, 1); col != 0 {
			t.Fatalf("seed %d: 이기는 수 우선 = %d, want 0", seed, col)
		}

		// 내주는 줄 피하기: 노랑이 (4,1) (4,2) (4,3) 을 갖고 (4,4) 가 비어 있다.
		// (5,4) 가 빈칸이라 빨강이 4번 줄에 두면 노랑이 그 위에서 넷을 잇는다.
		var trap SMBoard
		trap[5][1], trap[5][2], trap[5][3] = 1, 2, 1
		trap[4][1], trap[4][2], trap[4][3] = 2, 2, 2
		trap[5][0], trap[5][6] = 1, 1
		trap[4][0] = 1 // (4,0) 을 막아 노랑의 바로 이기는 수를 없앤다
		before := trap
		if col := brain.chooseCol(&trap, 1); col == 4 {
			t.Fatalf("seed %d: 두면 상대가 바로 이기는 4번 줄을 골랐다", seed)
		}
		if trap != before {
			t.Fatalf("seed %d: chooseCol 이 판을 바꿔 놓았다", seed)
		}
	}

	// 둘 곳이 없으면 -1
	full := smDrawTarget()
	if col := newSMBrain(rand.New(rand.NewSource(1))).chooseCol(&full, 1); col != -1 {
		t.Fatalf("가득 찬 판에서 고른 줄 = %d, want -1", col)
	}
}

// smSelfPlay red·yellow 가 고르는 대로 한 판을 끝까지 둔다.
// 고른 줄이 서버 검증(Drop)에 걸리면 실패다. 승자와 수의 개수를 돌려준다.
func smSelfPlay(t *testing.T, red, yellow func(g *SMGame) int) (SMColor, int) {
	t.Helper()
	g := NewSMGame("selfplay")
	g.AddPlayer("빨강")
	g.AddPlayer("노랑")
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	for g.Phase == SMPhasePlay {
		if g.MoveCount > SMMaxMoves {
			t.Fatalf("수가 %d개를 넘었다", SMMaxMoves)
		}
		color := g.CurrentColor
		pick := red
		if color == SMYellow {
			pick = yellow
		}
		col := pick(g)
		if err := g.Drop(color, col); err != nil {
			t.Fatalf("%d번째 수: %v 의 줄 %d 이 거부됨: %v", g.MoveCount, color, col, err)
		}
	}
	if g.Phase != SMPhaseGameOver {
		t.Fatalf("끝나지 않은 판: phase=%v", g.Phase)
	}
	return g.Winner, g.MoveCount
}

// smBotPicker 연습봇 brain 으로 두는 선택 함수
func smBotPicker(brain *smBrain) func(g *SMGame) int {
	return func(g *SMGame) int {
		board := g.Board
		return brain.chooseCol(&board, smStone(g.CurrentColor))
	}
}

// smRandomPicker 무작위 합법 수 봇
func smRandomPicker(rng *rand.Rand) func(g *SMGame) int {
	return func(g *SMGame) int {
		legal := g.LegalCols()
		return legal[rng.Intn(len(legal))]
	}
}

// TestSMBotSelfPlay 봇끼리 200판: 전부 완주하고 불법 수가 없어야 한다. 분포는 로그로 남긴다.
func TestSMBotSelfPlay(t *testing.T) {
	const games = 200
	wins := map[SMColor]int{}
	totalMoves := 0
	minMoves, maxMoves := SMMaxMoves+1, 0
	for i := 0; i < games; i++ {
		red := newSMBrain(rand.New(rand.NewSource(int64(1000 + i))))
		yellow := newSMBrain(rand.New(rand.NewSource(int64(5000 + i))))
		winner, moves := smSelfPlay(t, smBotPicker(red), smBotPicker(yellow))
		wins[winner]++
		totalMoves += moves
		if moves < minMoves {
			minMoves = moves
		}
		if moves > maxMoves {
			maxMoves = moves
		}
	}
	t.Logf("봇 대 봇 %d판: 완주 %d/%d, 평균 %.1f수 (최소 %d, 최대 %d), 빨강 승 %d, 노랑 승 %d, 무승부 %d",
		games, games, games, float64(totalMoves)/games, minMoves, maxMoves,
		wins[SMRed], wins[SMYellow], wins[""])

	if minMoves < 2*SMConnect-1 {
		t.Fatalf("최소 수 %d: 7수보다 빨리 끝날 수 없다", minMoves)
	}
	if wins[SMRed] == games || wins[SMYellow] == games {
		t.Fatalf("한쪽이 전부 이겼다: 빨강 %d, 노랑 %d", wins[SMRed], wins[SMYellow])
	}
}

// TestSMBotBeatsRandom 무작위 합법 수 봇 상대 200판 (선공·후공 100판씩) 승률 95% 이상
func TestSMBotBeatsRandom(t *testing.T) {
	const games = 200
	botWins, randomWins, draws := 0, 0, 0
	winsAs := map[SMColor]int{}
	totalMoves := 0
	for i := 0; i < games; i++ {
		brain := newSMBrain(rand.New(rand.NewSource(int64(2000 + i))))
		random := smRandomPicker(rand.New(rand.NewSource(int64(9000 + i))))

		botColor := SMRed
		red, yellow := smBotPicker(brain), random
		if i%2 == 1 {
			botColor = SMYellow
			red, yellow = random, smBotPicker(brain)
		}

		winner, moves := smSelfPlay(t, red, yellow)
		totalMoves += moves
		switch winner {
		case botColor:
			botWins++
			winsAs[botColor]++
		case "":
			draws++
		default:
			randomWins++
		}
	}
	rate := float64(botWins) / games * 100
	t.Logf("봇 대 무작위 %d판: 봇 승 %d (빨강으로 %d, 노랑으로 %d), 무작위 승 %d, 무승부 %d, 승률 %.1f%%, 평균 %.1f수",
		games, botWins, winsAs[SMRed], winsAs[SMYellow], randomWins, draws, rate, float64(totalMoves)/games)

	if rate < 95 {
		t.Fatalf("무작위 봇 상대 승률 %.1f%%, want 95%% 이상", rate)
	}
}
