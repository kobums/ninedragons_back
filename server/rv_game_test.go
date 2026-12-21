package server

import (
	"math/rand"
	"testing"
)

// ==================== 리버시 규칙 유닛 테스트 ====================

// newStartedRVGame 2인 입장 → 플레이 시작 상태의 게임
func newStartedRVGame(t *testing.T) *RVGame {
	t.Helper()
	g := NewRVGame("test")
	color, err := g.AddPlayer("흑돌")
	if err != nil || color != RVBlack {
		t.Fatalf("첫 입장자 = %v (err=%v), want black", color, err)
	}
	color, err = g.AddPlayer("백돌")
	if err != nil || color != RVWhite {
		t.Fatalf("둘째 입장자 = %v (err=%v), want white", color, err)
	}
	if _, err := g.AddPlayer("셋째"); err == nil {
		t.Fatal("세 번째 입장인데 에러가 없다")
	}
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	return g
}

// rvBoardFromText 그림으로 판을 만든다. '.' 빈칸, 'B' 흑, 'W' 백. 8줄 × 8글자.
func rvBoardFromText(t *testing.T, rows [RVBoardSize]string) RVBoard {
	t.Helper()
	var b RVBoard
	for r, line := range rows {
		if len(line) != RVBoardSize {
			t.Fatalf("%d행 길이 = %d, want %d", r, len(line), RVBoardSize)
		}
		for c, ch := range line {
			switch ch {
			case 'B':
				b[r][c] = 1
			case 'W':
				b[r][c] = 2
			case '.':
			default:
				t.Fatalf("알 수 없는 글자 %q", ch)
			}
		}
	}
	return b
}

func rvCellSet(cells []RVCell) map[RVCell]bool {
	set := map[RVCell]bool{}
	for _, c := range cells {
		set[c] = true
	}
	return set
}

func assertRVCells(t *testing.T, label string, got, want []RVCell) {
	t.Helper()
	gotSet, wantSet := rvCellSet(got), rvCellSet(want)
	if len(got) != len(want) || len(gotSet) != len(wantSet) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for c := range wantSet {
		if !gotSet[c] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

// TestRVStart 시작 배치·선공·첫 둘 곳
func TestRVStart(t *testing.T) {
	g := newStartedRVGame(t)

	if g.Phase != RVPhasePlay || g.CurrentColor != RVBlack {
		t.Fatalf("phase=%v current=%v, want play/black", g.Phase, g.CurrentColor)
	}
	if g.Board[3][3] != 2 || g.Board[3][4] != 1 || g.Board[4][3] != 1 || g.Board[4][4] != 2 {
		t.Fatalf("시작 배치가 다르다: %v", g.Board)
	}
	black, white := rvCount(&g.Board)
	if black != 2 || white != 2 {
		t.Fatalf("시작 돌 수 = %d 대 %d, want 2 대 2", black, white)
	}
	if g.LastMove != nil || g.LastFlipped == nil || len(g.LastFlipped) != 0 || g.MoveCount != 0 {
		t.Fatalf("시작 상태 이상: lastMove=%v lastFlipped=%v moveCount=%d", g.LastMove, g.LastFlipped, g.MoveCount)
	}
	assertRVCells(t, "흑의 첫 둘 곳", g.LegalMoves(), []RVCell{{2, 3}, {3, 2}, {4, 5}, {5, 4}})
	assertRVCells(t, "백의 둘 곳", rvLegalMoves(&g.Board, 2), []RVCell{{2, 4}, {3, 5}, {4, 2}, {5, 3}})
}

// TestRVPlaceFlips 첫 수: 끼인 돌 하나가 뒤집히고 차례가 넘어간다
func TestRVPlaceFlips(t *testing.T) {
	g := newStartedRVGame(t)

	if err := g.Place(RVBlack, 2, 3); err != nil {
		t.Fatalf("정상 수 실패: %v", err)
	}
	if g.Board[2][3] != 1 || g.Board[3][3] != 1 {
		t.Fatalf("돌이 놓이거나 뒤집히지 않았다: %v", g.Board)
	}
	assertRVCells(t, "lastFlipped", g.LastFlipped, []RVCell{{3, 3}})
	if g.LastMove == nil || *g.LastMove != (RVCell{2, 3}) {
		t.Fatalf("lastMove = %v, want (2,3)", g.LastMove)
	}
	black, white := rvCount(&g.Board)
	if black != 4 || white != 1 {
		t.Fatalf("돌 수 = %d 대 %d, want 4 대 1", black, white)
	}
	if g.MoveCount != 1 || g.CurrentColor != RVWhite || g.LastPassed != "" {
		t.Fatalf("moveCount=%d current=%v passed=%q", g.MoveCount, g.CurrentColor, g.LastPassed)
	}
}

// TestRVFlipsAllDirections 여덟 방향을 한 번에 뒤집고, 내 돌로 막히지 않은 줄은 그대로 둔다
func TestRVFlipsAllDirections(t *testing.T) {
	board := rvBoardFromText(t, [RVBoardSize]string{
		"B..B..B.",
		".W.W.W..",
		"..WWW...",
		"BWW.WWWB",
		"..WWW...",
		".W.W.W..",
		"B..W..W.",
		"...B....",
	})
	// (3,3) 에 흑: 위·아래·왼쪽·오른쪽·대각 셋은 흑으로 막혀 뒤집힌다.
	// 오른쪽 아래 대각 (4,4)(5,5)(6,6) 은 (7,7) 이 비어 있어 뒤집히지 않는다.
	flips := rvFlips(&board, 3, 3, 1)
	assertRVCells(t, "뒤집히는 칸", flips, []RVCell{
		{2, 2}, {1, 1}, // 왼쪽 위
		{2, 3}, {1, 3}, // 위
		{2, 4}, {1, 5}, // 오른쪽 위
		{3, 2}, {3, 1}, // 왼쪽
		{3, 4}, {3, 5}, {3, 6}, // 오른쪽
		{4, 2}, {5, 1}, // 왼쪽 아래
		{4, 3}, {5, 3}, {6, 3}, // 아래
	})

	next := rvApply(board, 3, 3, 1, flips)
	if next[4][4] != 2 || next[5][5] != 2 || next[6][6] != 2 {
		t.Fatal("막히지 않은 줄의 돌이 뒤집혔다")
	}
	if board[3][3] != 0 {
		t.Fatal("rvApply 가 원본 판을 바꿨다")
	}

	// 돌이 있는 칸, 판 밖, 상대 돌과 붙지 않은 칸은 뒤집을 것이 없다
	if len(rvFlips(&board, 0, 0, 1)) != 0 || len(rvFlips(&board, -1, 3, 1)) != 0 || len(rvFlips(&board, 7, 7, 2)) != 0 {
		t.Fatal("둘 수 없는 칸인데 뒤집히는 칸이 나왔다")
	}
}

// TestRVPlaceErrors 거부 경로: 차례·판 밖·돌 있는 칸·뒤집을 돌 없는 칸. 거부된 수는 상태를 바꾸지 않는다.
func TestRVPlaceErrors(t *testing.T) {
	g := newStartedRVGame(t)
	before := g.Board

	if err := g.Place(RVWhite, 2, 4); err == nil {
		t.Fatal("백이 먼저 두는데 에러가 없다")
	}
	if err := g.Place(RVBlack, -1, 3); err == nil {
		t.Fatal("판 밖인데 에러가 없다")
	}
	if err := g.Place(RVBlack, 3, RVBoardSize); err == nil {
		t.Fatal("판 밖인데 에러가 없다")
	}
	if err := g.Place(RVBlack, 3, 3); err == nil {
		t.Fatal("돌이 있는 칸인데 에러가 없다")
	}
	if err := g.Place(RVBlack, 0, 0); err == nil {
		t.Fatal("뒤집을 돌이 없는 칸인데 에러가 없다")
	}
	// 백에게는 둘 곳이지만 흑에게는 아닌 칸
	if err := g.Place(RVBlack, 2, 4); err == nil {
		t.Fatal("흑이 뒤집을 수 없는 칸인데 에러가 없다")
	}
	if g.Board != before || g.MoveCount != 0 || g.CurrentColor != RVBlack || g.LastMove != nil {
		t.Fatal("거부된 수가 상태에 반영됐다")
	}
}

// TestRVAutoPassAndWipeout 상대에게 둘 곳이 없으면 자동 패스, 양쪽 다 없으면 종료
func TestRVAutoPassAndWipeout(t *testing.T) {
	g := newStartedRVGame(t)
	g.Board = rvBoardFromText(t, [RVBoardSize]string{
		"BW......",
		"........",
		"........",
		"........",
		"........",
		"........",
		"........",
		"BW......",
	})

	// 흑 (0,2): 백은 남은 돌 (7,1) 로 끼울 수 있는 흑이 없다 → 패스, 다시 흑 차례
	if err := g.Place(RVBlack, 0, 2); err != nil {
		t.Fatalf("흑 (0,2) 실패: %v", err)
	}
	if g.Phase != RVPhasePlay {
		t.Fatalf("phase = %v, want play", g.Phase)
	}
	if g.LastPassed != RVWhite || g.CurrentColor != RVBlack {
		t.Fatalf("passed=%q current=%v, want white 패스·black 차례", g.LastPassed, g.CurrentColor)
	}
	assertRVCells(t, "패스 뒤 흑의 둘 곳", g.LegalMoves(), []RVCell{{7, 2}})
	if err := g.Place(RVWhite, 7, 2); err == nil {
		t.Fatal("패스한 백이 두는데 에러가 없다")
	}

	// 흑 (7,2): 백 돌이 모두 사라져 양쪽 다 둘 곳이 없다 → 돌 수로 종료
	if err := g.Place(RVBlack, 7, 2); err != nil {
		t.Fatalf("흑 (7,2) 실패: %v", err)
	}
	if g.Phase != RVPhaseGameOver || g.Winner != RVBlack || g.EndReason != "count" {
		t.Fatalf("phase=%v winner=%q reason=%q, want game_over/black/count", g.Phase, g.Winner, g.EndReason)
	}
	if g.CurrentColor != "" || g.LastPassed != "" {
		t.Fatalf("종료 후 current=%q passed=%q, want 빈 값", g.CurrentColor, g.LastPassed)
	}
	black, white := rvCount(&g.Board)
	if black != 6 || white != 0 {
		t.Fatalf("최종 돌 수 = %d 대 %d, want 6 대 0", black, white)
	}
	if moves := g.LegalMoves(); moves == nil || len(moves) != 0 {
		t.Fatalf("종료 후 둘 곳 = %v, want 빈 슬라이스", moves)
	}
	if g.MoveCount != 2 {
		t.Fatalf("moveCount = %d, want 2 (패스는 세지 않는다)", g.MoveCount)
	}
	if err := g.Place(RVBlack, 5, 5); err == nil {
		t.Fatal("종료 후 수인데 에러가 없다")
	}
}

// TestRVEndWhiteWinsAndDraw 돌 수가 많은 쪽 승리, 같으면 무승부
func TestRVEndWhiteWinsAndDraw(t *testing.T) {
	// 백 승: 흑이 마지막으로 하나 뒤집어도 백이 더 많다
	g := newStartedRVGame(t)
	g.Board = rvBoardFromText(t, [RVBoardSize]string{
		"BW......",
		"........",
		"........",
		"........",
		"........",
		".....W.W",
		"........",
		".....W.W",
	})
	if err := g.Place(RVBlack, 0, 2); err != nil {
		t.Fatalf("흑 (0,2) 실패: %v", err)
	}
	if g.Phase != RVPhaseGameOver || g.Winner != RVWhite || g.EndReason != "count" {
		t.Fatalf("phase=%v winner=%q reason=%q, want game_over/white/count", g.Phase, g.Winner, g.EndReason)
	}

	// 무승부: 3 대 3
	g = newStartedRVGame(t)
	g.Board = rvBoardFromText(t, [RVBoardSize]string{
		"BW......",
		"........",
		"........",
		"........",
		"........",
		".......W",
		"........",
		".....W.W",
	})
	if err := g.Place(RVBlack, 0, 2); err != nil {
		t.Fatalf("흑 (0,2) 실패: %v", err)
	}
	if g.Phase != RVPhaseGameOver || g.Winner != "" || g.EndReason != "draw" {
		t.Fatalf("phase=%v winner=%q reason=%q, want game_over/무승부/draw", g.Phase, g.Winner, g.EndReason)
	}
	black, white := rvCount(&g.Board)
	if black != 3 || white != 3 {
		t.Fatalf("최종 돌 수 = %d 대 %d, want 3 대 3", black, white)
	}
}

// TestRVRandomPlayoutInvariants 무작위 대국 300판: 둘 곳 목록과 Place 판정이 일치하고,
// 돌 수·수 수·종료 조건이 항상 맞는다.
func TestRVRandomPlayoutInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	passes := 0
	for n := 0; n < 300; n++ {
		g := newStartedRVGame(t)
		for g.Phase == RVPhasePlay {
			color := g.CurrentColor
			moves := g.LegalMoves()
			if len(moves) == 0 {
				t.Fatalf("판 %d: 진행 중인데 %v 의 둘 곳이 없다", n, color)
			}
			legal := rvCellSet(moves)

			// 둘 곳이 아닌 칸은 전부 거부되고 상태가 그대로다
			before := *g
			for r := 0; r < RVBoardSize; r++ {
				for c := 0; c < RVBoardSize; c++ {
					if legal[RVCell{r, c}] {
						continue
					}
					if err := g.Place(color, r, c); err == nil {
						t.Fatalf("판 %d: 둘 곳이 아닌 (%d,%d) 가 받아들여졌다", n, r, c)
					}
				}
			}
			if g.Board != before.Board || g.MoveCount != before.MoveCount || g.CurrentColor != before.CurrentColor {
				t.Fatalf("판 %d: 거부된 수가 상태를 바꿨다", n)
			}

			m := moves[rng.Intn(len(moves))]
			blackBefore, whiteBefore := rvCount(&g.Board)
			if err := g.Place(color, m.Row, m.Col); err != nil {
				t.Fatalf("판 %d: 둘 곳 (%d,%d) 가 거부됐다: %v", n, m.Row, m.Col, err)
			}
			if g.LastPassed != "" {
				passes++
				if g.LastPassed != rvOther(color) || g.CurrentColor != color {
					t.Fatalf("판 %d: 패스 기록 이상 passed=%q current=%q", n, g.LastPassed, g.CurrentColor)
				}
			}

			// 놓은 돌 하나 + 뒤집힌 만큼 옮겨 간다
			black, white := rvCount(&g.Board)
			flipped := len(g.LastFlipped)
			wantBlack, wantWhite := blackBefore+1+flipped, whiteBefore-flipped
			if color == RVWhite {
				wantBlack, wantWhite = blackBefore-flipped, whiteBefore+1+flipped
			}
			if flipped == 0 || black != wantBlack || white != wantWhite {
				t.Fatalf("판 %d: 돌 수 %d 대 %d, want %d 대 %d (뒤집힘 %d)", n, black, white, wantBlack, wantWhite, flipped)
			}
			if black+white != 4+g.MoveCount {
				t.Fatalf("판 %d: 돌 합 %d, want %d", n, black+white, 4+g.MoveCount)
			}
		}

		if rvHasMove(&g.Board, 1) || rvHasMove(&g.Board, 2) {
			t.Fatalf("판 %d: 둘 곳이 남았는데 끝났다", n)
		}
		black, white := rvCount(&g.Board)
		switch {
		case black > white && (g.Winner != RVBlack || g.EndReason != "count"),
			white > black && (g.Winner != RVWhite || g.EndReason != "count"),
			black == white && (g.Winner != "" || g.EndReason != "draw"):
			t.Fatalf("판 %d: %d 대 %d 인데 winner=%q reason=%q", n, black, white, g.Winner, g.EndReason)
		}
		if g.MoveCount > RVBoardSize*RVBoardSize-4 {
			t.Fatalf("판 %d: moveCount = %d", n, g.MoveCount)
		}
	}
	if passes == 0 {
		t.Fatal("300판 동안 패스가 한 번도 없었다 (패스 경로가 검증되지 않음)")
	}
}

// ==================== 봇 품질 ====================

// rvTestStateMsg 봇에게 줄 스냅샷 메시지 (허브가 보내는 것과 같은 필드)
func rvTestStateMsg(g *RVGame, viewer RVColor) RVMessage {
	rows := make([][]int, RVBoardSize)
	for r := range rows {
		rows[r] = append([]int{}, g.Board[r][:]...)
	}
	return RVMessage{Type: RVMsgGameState, Payload: rvBotState{
		YourColor:    string(viewer),
		CurrentColor: string(g.CurrentColor),
		Board:        rows,
	}}
}

// rvTestPlayer 한 수를 고르는 쪽 (봇 또는 무작위)
type rvTestPlayer func(g *RVGame, color RVColor) RVCell

func rvBotPlayer(t *testing.T, brain *rvBrain) rvTestPlayer {
	return func(g *RVGame, color RVColor) RVCell {
		// 내 차례가 아닌 스냅샷에는 응답하지 않아야 한다
		if reply := brain.decide(rvTestStateMsg(g, rvOther(color))); reply != nil {
			t.Fatalf("봇이 상대 차례에 수를 냈다: %v", reply)
		}
		reply := brain.decide(rvTestStateMsg(g, color))
		if reply == nil || reply.Type != RVMsgMove {
			t.Fatalf("봇이 자기 차례에 수를 내지 않았다 (%v 차례, 수 %d)", color, g.MoveCount)
		}
		move := reply.Payload.(RVMovePayload)
		return RVCell{Row: move.Row, Col: move.Col}
	}
}

func rvRandomPlayer(rng *rand.Rand) rvTestPlayer {
	return func(g *RVGame, _ RVColor) RVCell {
		moves := g.LegalMoves()
		return moves[rng.Intn(len(moves))]
	}
}

// rvPlayOut 한 판을 끝까지 둔다. 불법 수가 나오면 실패. 끝나지 않으면 false.
func rvPlayOut(t *testing.T, black, white rvTestPlayer) (*RVGame, bool) {
	t.Helper()
	g := NewRVGame("sim")
	g.AddPlayer("흑")
	g.AddPlayer("백")
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	// 한 판은 많아야 60수다. 넉넉히 잡아 무한 반복을 막는다.
	for turn := 0; turn < 200 && g.Phase == RVPhasePlay; turn++ {
		color := g.CurrentColor
		player := black
		if color == RVWhite {
			player = white
		}
		m := player(g, color)
		if err := g.Place(color, m.Row, m.Col); err != nil {
			t.Fatalf("%v 의 수 (%d,%d) 가 거부됐다: %v", color, m.Row, m.Col, err)
		}
	}
	return g, g.Phase == RVPhaseGameOver
}

// TestRVBotQuality 봇끼리 200판, 무작위 봇 상대 200판 (흑·백 100판씩)
func TestRVBotQuality(t *testing.T) {
	const games = 200

	// ---- 봇 대 봇 ----
	done, blackWins, whiteWins, draws, moveSum, marginSum := 0, 0, 0, 0, 0, 0
	distinct := map[RVBoard]bool{}
	for n := 0; n < games; n++ {
		blackBrain := newRVBrain(rand.New(rand.NewSource(int64(1000 + n))))
		whiteBrain := newRVBrain(rand.New(rand.NewSource(int64(5000 + n))))
		g, ok := rvPlayOut(t, rvBotPlayer(t, blackBrain), rvBotPlayer(t, whiteBrain))
		if !ok {
			continue
		}
		done++
		moveSum += g.MoveCount
		distinct[g.Board] = true
		black, white := rvCount(&g.Board)
		switch g.Winner {
		case RVBlack:
			blackWins++
			marginSum += black - white
		case RVWhite:
			whiteWins++
			marginSum += white - black
		default:
			draws++
		}
	}
	t.Logf("봇 대 봇 %d판: 완주 %d (%.1f%%), 평균 %.1f수, 흑 승 %d · 백 승 %d · 무 %d, 평균 돌 차이 %.1f, 서로 다른 최종 판 %d",
		games, done, 100*float64(done)/games, float64(moveSum)/float64(done),
		blackWins, whiteWins, draws, float64(marginSum)/float64(done), len(distinct))
	if done != games {
		t.Fatalf("봇 대 봇 완주 %d/%d", done, games)
	}
	if blackWins < games/5 || whiteWins < games/5 {
		t.Fatalf("봇 대 봇 결과가 한쪽으로 쏠렸다: 흑 %d · 백 %d · 무 %d", blackWins, whiteWins, draws)
	}
	if len(distinct) < games/2 {
		t.Fatalf("봇 대 봇이 같은 판을 되풀이한다: 서로 다른 최종 판 %d/%d", len(distinct), games)
	}

	// ---- 봇 대 무작위 (봇이 흑 100판, 백 100판) ----
	botWins, botLosses, botDraws, rdone, rmoveSum := 0, 0, 0, 0, 0
	winsAs := map[RVColor]int{}
	for n := 0; n < games; n++ {
		brain := newRVBrain(rand.New(rand.NewSource(int64(9000 + n))))
		random := rvRandomPlayer(rand.New(rand.NewSource(int64(20000 + n))))
		botColor := RVBlack
		var g *RVGame
		var ok bool
		if n%2 == 0 {
			g, ok = rvPlayOut(t, rvBotPlayer(t, brain), random)
		} else {
			botColor = RVWhite
			g, ok = rvPlayOut(t, random, rvBotPlayer(t, brain))
		}
		if !ok {
			continue
		}
		rdone++
		rmoveSum += g.MoveCount
		switch g.Winner {
		case botColor:
			botWins++
			winsAs[botColor]++
		case "":
			botDraws++
		default:
			botLosses++
		}
	}
	t.Logf("봇 대 무작위 %d판: 완주 %d (%.1f%%), 평균 %.1f수, 봇 승 %d · 패 %d · 무 %d (승률 %.1f%%, 흑으로 %d/%d · 백으로 %d/%d)",
		games, rdone, 100*float64(rdone)/games, float64(rmoveSum)/float64(rdone),
		botWins, botLosses, botDraws, 100*float64(botWins)/games,
		winsAs[RVBlack], games/2, winsAs[RVWhite], games/2)
	if rdone != games {
		t.Fatalf("봇 대 무작위 완주 %d/%d", rdone, games)
	}
	if botWins*100 < games*90 {
		t.Fatalf("무작위 봇 상대 승률 %.1f%%, want 90%% 이상", 100*float64(botWins)/games)
	}
}

// TestRVBotTakesCorner 귀를 둘 수 있으면 귀를 고른다 (중반 판단의 기본)
func TestRVBotTakesCorner(t *testing.T) {
	board := rvBoardFromText(t, [RVBoardSize]string{
		".WB.....",
		"..WW....",
		"..BWB...",
		"..WBWB..",
		"..BWBW..",
		"...BWB..",
		"........",
		"........",
	})
	for seed := int64(0); seed < 20; seed++ {
		brain := newRVBrain(rand.New(rand.NewSource(seed)))
		cell, ok := brain.pick(&board, 1)
		if !ok {
			t.Fatal("둘 곳이 있는데 봇이 고르지 못했다")
		}
		if cell != (RVCell{0, 0}) {
			t.Fatalf("seed %d: 봇의 수 = %v, want 귀 (0,0)", seed, cell)
		}
	}
}

// TestRVBotNoMoves 둘 곳이 없거나 판이 깨진 스냅샷에는 응답하지 않는다
func TestRVBotNoMoves(t *testing.T) {
	brain := newRVBrain(rand.New(rand.NewSource(1)))

	var empty RVBoard
	if _, ok := brain.pick(&empty, 1); ok {
		t.Fatal("빈 판에서 봇이 수를 골랐다")
	}
	if reply := brain.decide(RVMessage{Type: RVMsgGameState, Payload: rvBotState{
		YourColor: "black", CurrentColor: "black", Board: [][]int{{0, 0}},
	}}); reply != nil {
		t.Fatalf("깨진 판인데 응답했다: %v", reply)
	}
	if reply := brain.decide(RVMessage{Type: RVMsgEvent}); reply != nil {
		t.Fatalf("스냅샷이 아닌데 응답했다: %v", reply)
	}
	// 종료 후 스냅샷 (currentColor 가 빈 값)
	g := NewRVGame("x")
	g.AddPlayer("a")
	g.AddPlayer("b")
	g.Start()
	g.CurrentColor = ""
	if reply := brain.decide(rvTestStateMsg(g, RVBlack)); reply != nil {
		t.Fatalf("끝난 판인데 응답했다: %v", reply)
	}
}
