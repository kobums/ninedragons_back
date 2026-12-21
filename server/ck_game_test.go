package server

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// ==================== 체커 규칙 유닛 테스트 ====================

// newStartedCKGame 2인 입장 → 플레이 시작 상태의 게임
func newStartedCKGame(t *testing.T) *CKGame {
	t.Helper()
	g := NewCKGame("test")
	color, err := g.AddPlayer("흑말")
	if err != nil || color != CKBlack {
		t.Fatalf("첫 입장자 = %v (err=%v), want black", color, err)
	}
	color, err = g.AddPlayer("백말")
	if err != nil || color != CKWhite {
		t.Fatalf("둘째 입장자 = %v (err=%v), want white", color, err)
	}
	if err := g.Start(); err != nil {
		t.Fatalf("Start 실패: %v", err)
	}
	if g.CurrentColor != CKBlack {
		t.Fatalf("선공 = %v, want black", g.CurrentColor)
	}
	return g
}

// ckPiece 테스트 배치용 말 하나
type ckPiece struct {
	row, col, piece int
}

// newCKGameWithBoard 시작한 게임의 판을 주어진 배치로 바꾼다 (turn 차례)
func newCKGameWithBoard(t *testing.T, turn CKColor, pieces ...ckPiece) *CKGame {
	t.Helper()
	g := newStartedCKGame(t)
	g.Board = ckBoard{}
	for _, p := range pieces {
		if (p.row+p.col)%2 == 0 {
			t.Fatalf("테스트 배치 오류: (%d,%d) 는 밝은 칸이다", p.row, p.col)
		}
		g.Board[p.row][p.col] = p.piece
	}
	g.CurrentColor = turn
	return g
}

func ckCells(coords ...int) []CKCell {
	cells := []CKCell{}
	for i := 0; i+1 < len(coords); i += 2 {
		cells = append(cells, CKCell{Row: coords[i], Col: coords[i+1]})
	}
	return cells
}

func ckSameCells(a, b []CKCell) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ckFindMove 합법 수 목록에서 from·path 가 같은 수를 찾는다
func ckFindMove(moves []CKMove, from CKCell, path []CKCell) *CKMove {
	for i := range moves {
		if ckSamePath(moves[i], from, path) {
			return &moves[i]
		}
	}
	return nil
}

// TestCKInitialSetup 시작 배치: 어두운 칸에 12개씩, 흑 선공, 첫 수 7가지
func TestCKInitialSetup(t *testing.T) {
	g := newStartedCKGame(t)

	black, white := ckCount(&g.Board)
	if black != 12 || white != 12 {
		t.Fatalf("말 수 = 흑 %d 백 %d, want 12/12", black, white)
	}
	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			piece := g.Board[r][c]
			if (r+c)%2 == 0 && piece != CKEmpty {
				t.Fatalf("밝은 칸 (%d,%d) 에 말이 있다", r, c)
			}
			if piece == CKWhiteMan && r > 2 {
				t.Fatalf("백 말이 (%d,%d) 에 있다", r, c)
			}
			if piece == CKBlackMan && r < 5 {
				t.Fatalf("흑 말이 (%d,%d) 에 있다", r, c)
			}
		}
	}

	moves := g.LegalMoves()
	if len(moves) != 7 {
		t.Fatalf("첫 수 %d가지, want 7", len(moves))
	}
	if ckHasCapture(moves) {
		t.Fatal("시작 자리에 잡는 수가 있다")
	}
	for _, m := range moves {
		if len(m.Path) != 1 || m.Captures == nil || len(m.Captures) != 0 {
			t.Fatalf("일반 이동의 꼴이 이상하다: %+v", m)
		}
		if m.From.Row != 5 || m.Path[0].Row != 4 {
			t.Fatalf("흑 말이 위로 한 칸 가는 수가 아니다: %+v", m)
		}
	}
}

// TestCKSimpleMove 일반 이동: 판·차례·수 계수·직전 수 반영
func TestCKSimpleMove(t *testing.T) {
	g := newStartedCKGame(t)

	result, err := g.Move(CKBlack, CKCell{5, 0}, ckCells(4, 1))
	if err != nil {
		t.Fatalf("일반 이동 실패: %v", err)
	}
	if result.Captured != 0 || result.Crowned {
		t.Fatalf("결과 = %+v, want 잡기·승격 없음", result)
	}
	if g.Board[5][0] != CKEmpty || g.Board[4][1] != CKBlackMan {
		t.Fatal("이동이 판에 반영되지 않았다")
	}
	if g.CurrentColor != CKWhite || g.MoveCount != 1 || g.QuietMoves != 0 {
		t.Fatalf("이동 후 상태: current=%v moveCount=%d quiet=%d", g.CurrentColor, g.MoveCount, g.QuietMoves)
	}
	if g.LastMove == nil || g.LastMove.From != (CKCell{5, 0}) || !ckSameCells(g.LastMove.Path, ckCells(4, 1)) {
		t.Fatalf("lastMove = %+v", g.LastMove)
	}

	// 백 말은 아래로 움직인다
	if _, err := g.Move(CKWhite, CKCell{2, 1}, ckCells(3, 0)); err != nil {
		t.Fatalf("백 일반 이동 실패: %v", err)
	}
	if g.Board[3][0] != CKWhiteMan || g.CurrentColor != CKBlack {
		t.Fatal("백 이동이 반영되지 않았다")
	}
}

// TestCKManCannotMoveBackward 말은 뒤로 가지도 뒤쪽 말을 잡지도 못한다
func TestCKManCannotMoveBackward(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{3, 2, CKBlackMan},
		ckPiece{4, 3, CKWhiteMan}, // 흑 말의 뒤쪽 대각선, 너머 (5,4) 는 비었다
	)
	moves := g.LegalMoves()
	if ckHasCapture(moves) {
		t.Fatalf("말이 뒤쪽을 잡는 수가 열거됐다: %+v", moves)
	}
	if len(moves) != 2 {
		t.Fatalf("수 %d가지, want 앞쪽 두 칸", len(moves))
	}
	if _, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(5, 4)); err == nil {
		t.Fatal("말의 뒤쪽 잡기가 허용됐다")
	}
	if _, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(4, 1)); err == nil {
		t.Fatal("말의 뒤쪽 이동이 허용됐다")
	}
}

// TestCKCaptureForced 잡을 수 있으면 일반 이동은 거부된다
func TestCKCaptureForced(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{4, 3, CKBlackMan},
		ckPiece{6, 1, CKBlackMan},
		ckPiece{3, 4, CKWhiteMan},
		ckPiece{0, 1, CKWhiteMan},
	)

	moves := g.LegalMoves()
	if len(moves) != 1 || !ckHasCapture(moves) {
		t.Fatalf("합법 수 = %+v, want 잡는 수 하나", moves)
	}
	if moves[0].From != (CKCell{4, 3}) || !ckSameCells(moves[0].Path, ckCells(2, 5)) ||
		!ckSameCells(moves[0].Captures, ckCells(3, 4)) {
		t.Fatalf("잡는 수 = %+v", moves[0])
	}

	before := g.Board
	if _, err := g.Move(CKBlack, CKCell{6, 1}, ckCells(5, 0)); err == nil {
		t.Fatal("잡을 수 있는데 다른 말의 일반 이동이 허용됐다")
	}
	if _, err := g.Move(CKBlack, CKCell{4, 3}, ckCells(3, 2)); err == nil {
		t.Fatal("잡을 수 있는데 같은 말의 일반 이동이 허용됐다")
	}
	if g.Board != before || g.MoveCount != 0 || g.CurrentColor != CKBlack {
		t.Fatal("거부된 수가 상태를 바꿨다")
	}

	result, err := g.Move(CKBlack, CKCell{4, 3}, ckCells(2, 5))
	if err != nil {
		t.Fatalf("잡기 실패: %v", err)
	}
	if result.Captured != 1 || g.Board[3][4] != CKEmpty || g.Board[2][5] != CKBlackMan || g.Board[4][3] != CKEmpty {
		t.Fatalf("잡기가 판에 반영되지 않았다: %+v", result)
	}
	if g.CurrentColor != CKWhite {
		t.Fatalf("잡은 뒤 차례 = %v, want white", g.CurrentColor)
	}
}

// TestCKDoubleCapture 2연속 잡기: 끝까지 간 수만 합법이다
func TestCKDoubleCapture(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{6, 1, CKBlackMan},
		ckPiece{5, 2, CKWhiteMan},
		ckPiece{3, 4, CKWhiteMan},
		ckPiece{0, 1, CKWhiteMan},
	)

	moves := g.LegalMoves()
	if len(moves) != 1 {
		t.Fatalf("합법 수 %d개, want 1: %+v", len(moves), moves)
	}
	if !ckSameCells(moves[0].Path, ckCells(4, 3, 2, 5)) || !ckSameCells(moves[0].Captures, ckCells(5, 2, 3, 4)) {
		t.Fatalf("연속 잡기 = %+v", moves[0])
	}

	// 중간에서 멈추는 수는 거부
	if _, err := g.Move(CKBlack, CKCell{6, 1}, ckCells(4, 3)); err == nil {
		t.Fatal("연속 잡기를 중간에서 멈추는 수가 허용됐다")
	}

	result, err := g.Move(CKBlack, CKCell{6, 1}, ckCells(4, 3, 2, 5))
	if err != nil {
		t.Fatalf("2연속 잡기 실패: %v", err)
	}
	if result.Captured != 2 {
		t.Fatalf("잡은 수 = %d, want 2", result.Captured)
	}
	if g.Board[5][2] != CKEmpty || g.Board[3][4] != CKEmpty || g.Board[2][5] != CKBlackMan {
		t.Fatal("2연속 잡기가 판에 반영되지 않았다")
	}
	if _, white := ckCount(&g.Board); white != 1 {
		t.Fatalf("백 말 %d개, want 1", white)
	}
}

// TestCKTripleCapture 3연속 잡기
func TestCKTripleCapture(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{7, 0, CKBlackMan},
		ckPiece{6, 1, CKWhiteMan},
		ckPiece{4, 3, CKWhiteMan},
		ckPiece{2, 5, CKWhiteMan},
		ckPiece{0, 1, CKWhiteMan},
	)

	moves := g.LegalMoves()
	if len(moves) != 1 {
		t.Fatalf("합법 수 %d개, want 1: %+v", len(moves), moves)
	}
	wantPath := ckCells(5, 2, 3, 4, 1, 6)
	wantCaps := ckCells(6, 1, 4, 3, 2, 5)
	if !ckSameCells(moves[0].Path, wantPath) || !ckSameCells(moves[0].Captures, wantCaps) {
		t.Fatalf("3연속 잡기 = %+v", moves[0])
	}

	result, err := g.Move(CKBlack, CKCell{7, 0}, wantPath)
	if err != nil {
		t.Fatalf("3연속 잡기 실패: %v", err)
	}
	if result.Captured != 3 || result.Crowned {
		t.Fatalf("결과 = %+v, want 3개 잡기·승격 없음", result)
	}
	if _, white := ckCount(&g.Board); white != 1 {
		t.Fatalf("백 말 %d개, want 1", white)
	}
	if g.Board[1][6] != CKBlackMan {
		t.Fatal("착지 칸에 흑 말이 없다")
	}
	if !ckSameCells(g.LastMove.Captures, wantCaps) {
		t.Fatalf("lastMove.captures = %+v", g.LastMove.Captures)
	}
}

// TestCKBranchingCapture 갈림길이 있는 연속 잡기는 수가 둘로 열거된다
func TestCKBranchingCapture(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{7, 2, CKBlackMan},
		ckPiece{6, 3, CKWhiteMan}, // 첫 잡기 (5,4) 착지
		ckPiece{4, 3, CKWhiteMan}, // 왼쪽 갈래 (3,2) 착지
		ckPiece{4, 5, CKWhiteMan}, // 오른쪽 갈래 (3,6) 착지
		ckPiece{0, 1, CKWhiteMan},
	)

	moves := g.LegalMoves()
	if len(moves) != 2 {
		t.Fatalf("합법 수 %d개, want 2: %+v", len(moves), moves)
	}
	left := ckFindMove(moves, CKCell{7, 2}, ckCells(5, 4, 3, 2))
	right := ckFindMove(moves, CKCell{7, 2}, ckCells(5, 4, 3, 6))
	if left == nil || right == nil {
		t.Fatalf("두 갈래가 모두 열거되지 않았다: %+v", moves)
	}
	if !ckSameCells(left.Captures, ckCells(6, 3, 4, 3)) || !ckSameCells(right.Captures, ckCells(6, 3, 4, 5)) {
		t.Fatalf("갈래별 잡힌 칸이 이상하다: %+v / %+v", left, right)
	}

	// 오른쪽 갈래를 고르면 왼쪽 말은 남는다
	if _, err := g.Move(CKBlack, CKCell{7, 2}, ckCells(5, 4, 3, 6)); err != nil {
		t.Fatalf("오른쪽 갈래 실패: %v", err)
	}
	if g.Board[4][3] != CKWhiteMan || g.Board[4][5] != CKEmpty || g.Board[6][3] != CKEmpty || g.Board[3][6] != CKBlackMan {
		t.Fatal("갈래 선택이 판에 바르게 반영되지 않았다")
	}
}

// TestCKCrownStopsCapture 잡는 도중 끝 줄에 닿으면 킹이 되고 그 수는 끝난다
func TestCKCrownStopsCapture(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{2, 1, CKBlackMan},
		ckPiece{1, 2, CKWhiteMan}, // 잡고 (0,3) 에 닿아 승격
		ckPiece{1, 4, CKWhiteMan}, // 킹이라면 (0,3) 에서 뒤로 더 잡을 수 있는 말
	)

	moves := g.LegalMoves()
	if len(moves) != 1 {
		t.Fatalf("합법 수 %d개, want 1: %+v", len(moves), moves)
	}
	if !ckSameCells(moves[0].Path, ckCells(0, 3)) || !ckSameCells(moves[0].Captures, ckCells(1, 2)) {
		t.Fatalf("승격으로 멈추는 수 = %+v", moves[0])
	}
	if _, err := g.Move(CKBlack, CKCell{2, 1}, ckCells(0, 3, 2, 5)); err == nil {
		t.Fatal("승격한 뒤 이어 잡는 수가 허용됐다")
	}

	result, err := g.Move(CKBlack, CKCell{2, 1}, ckCells(0, 3))
	if err != nil {
		t.Fatalf("승격 잡기 실패: %v", err)
	}
	if !result.Crowned || result.Captured != 1 {
		t.Fatalf("결과 = %+v, want 승격·1개 잡기", result)
	}
	if g.Board[0][3] != CKBlackKing {
		t.Fatalf("(0,3) = %d, want 흑 킹", g.Board[0][3])
	}
	if g.Board[1][4] != CKWhiteMan {
		t.Fatal("승격 뒤에 남아야 할 백 말이 사라졌다")
	}
	if g.CurrentColor != CKWhite {
		t.Fatalf("승격 뒤 차례 = %v, want white", g.CurrentColor)
	}
}

// TestCKCrownBySimpleMove 일반 이동으로 끝 줄에 닿아도 킹이 된다 (백)
func TestCKCrownBySimpleMove(t *testing.T) {
	g := newCKGameWithBoard(t, CKWhite,
		ckPiece{6, 1, CKWhiteMan},
		ckPiece{2, 5, CKBlackMan},
	)
	result, err := g.Move(CKWhite, CKCell{6, 1}, ckCells(7, 0))
	if err != nil {
		t.Fatalf("이동 실패: %v", err)
	}
	if !result.Crowned || g.Board[7][0] != CKWhiteKing {
		t.Fatalf("승격되지 않았다: %+v, (7,0)=%d", result, g.Board[7][0])
	}
}

// TestCKKingMovesAndCaptures 킹은 네 대각선으로 한 칸씩 움직이고 뒤쪽도 잡는다
func TestCKKingMovesAndCaptures(t *testing.T) {
	// 이동: 네 방향 한 칸 (멀리 날아가지 않는다)
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{3, 2, CKBlackKing},
		ckPiece{0, 7, CKWhiteMan},
	)
	moves := g.LegalMoves()
	if len(moves) != 4 {
		t.Fatalf("킹의 수 %d가지, want 4: %+v", len(moves), moves)
	}
	for _, want := range ckCells(2, 1, 2, 3, 4, 1, 4, 3) {
		if ckFindMove(moves, CKCell{3, 2}, []CKCell{want}) == nil {
			t.Fatalf("킹의 이동 %v 가 없다", want)
		}
	}
	if _, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(5, 4)); err == nil {
		t.Fatal("킹이 두 칸을 날아가는 수가 허용됐다")
	}
	if _, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(4, 3)); err != nil {
		t.Fatalf("킹의 뒤쪽 이동 실패: %v", err)
	}
	if g.Board[4][3] != CKBlackKing || g.QuietMoves != 1 {
		t.Fatalf("킹 이동 후 (4,3)=%d quiet=%d", g.Board[4][3], g.QuietMoves)
	}

	// 잡기: 뒤쪽 대각선의 말을 잡는다
	g = newCKGameWithBoard(t, CKBlack,
		ckPiece{3, 2, CKBlackKing},
		ckPiece{4, 3, CKWhiteMan},
		ckPiece{0, 7, CKWhiteMan},
	)
	moves = g.LegalMoves()
	if len(moves) != 1 || !ckSameCells(moves[0].Path, ckCells(5, 4)) {
		t.Fatalf("킹의 뒤쪽 잡기 = %+v", moves)
	}
	result, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(5, 4))
	if err != nil {
		t.Fatalf("킹의 뒤쪽 잡기 실패: %v", err)
	}
	if result.Captured != 1 || result.Crowned || g.Board[4][3] != CKEmpty || g.Board[5][4] != CKBlackKing {
		t.Fatalf("킹의 잡기가 반영되지 않았다: %+v", result)
	}
}

// TestCKKingCircularCapture 킹이 돌아서 출발 칸에 내려앉는 연속 잡기.
// 같은 말은 한 수 안에서 두 번 잡히지 않는다.
func TestCKKingCircularCapture(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{6, 3, CKBlackKing},
		ckPiece{5, 4, CKWhiteMan},
		ckPiece{3, 4, CKWhiteMan},
		ckPiece{3, 2, CKWhiteMan},
		ckPiece{5, 2, CKWhiteMan},
		ckPiece{0, 7, CKWhiteMan},
	)
	moves := g.LegalMoves()
	if len(moves) != 2 {
		t.Fatalf("합법 수 %d개, want 2 (시계·반시계): %+v", len(moves), moves)
	}
	for _, m := range moves {
		if len(m.Path) != 4 || len(m.Captures) != 4 {
			t.Fatalf("한 바퀴 잡기의 길이가 이상하다: %+v", m)
		}
		if m.Path[3] != m.From {
			t.Fatalf("출발 칸으로 돌아오지 않았다: %+v", m)
		}
		seen := map[CKCell]bool{}
		for _, c := range m.Captures {
			if seen[c] {
				t.Fatalf("같은 말을 두 번 잡았다: %+v", m)
			}
			seen[c] = true
		}
	}

	result, err := g.Move(CKBlack, moves[0].From, moves[0].Path)
	if err != nil {
		t.Fatalf("한 바퀴 잡기 실패: %v", err)
	}
	if result.Captured != 4 || g.Board[6][3] != CKBlackKing {
		t.Fatalf("한 바퀴 잡기 결과 = %+v, (6,3)=%d", result, g.Board[6][3])
	}
	if _, white := ckCount(&g.Board); white != 1 {
		t.Fatalf("백 말 %d개, want 1", white)
	}
}

// TestCKWinCaptureAll 상대 말을 모두 잡으면 승리
func TestCKWinCaptureAll(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{4, 3, CKBlackMan},
		ckPiece{3, 4, CKWhiteMan},
	)
	if _, err := g.Move(CKBlack, CKCell{4, 3}, ckCells(2, 5)); err != nil {
		t.Fatalf("마지막 잡기 실패: %v", err)
	}
	if g.Phase != CKPhaseGameOver || g.Winner != CKBlack || g.EndReason != "capture_all" {
		t.Fatalf("phase=%v winner=%v reason=%v, want game_over/black/capture_all", g.Phase, g.Winner, g.EndReason)
	}
	if g.CurrentColor != "" {
		t.Fatalf("종료 후 currentColor = %v, want 빈 값", g.CurrentColor)
	}
	if moves := g.LegalMoves(); moves == nil || len(moves) != 0 {
		t.Fatalf("종료 후 합법 수 = %+v, want 빈 배열", moves)
	}
	if _, err := g.Move(CKWhite, CKCell{0, 1}, ckCells(1, 0)); err == nil {
		t.Fatal("종료 후 수가 허용됐다")
	}
}

// TestCKWinNoMoves 상대 차례에 둘 수 있는 수가 없으면 승리
func TestCKWinNoMoves(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{5, 0, CKWhiteMan}, // 앞은 (6,1) 흑, 그 너머 (7,2) 도 흑이라 꼼짝 못 한다
		ckPiece{6, 1, CKBlackMan},
		ckPiece{7, 2, CKBlackMan},
		ckPiece{3, 6, CKBlackMan},
	)
	if len(ckLegalMoves(&g.Board, CKWhite)) != 0 {
		t.Fatal("테스트 배치 오류: 백이 둘 수 있는 수가 있다")
	}
	if _, err := g.Move(CKBlack, CKCell{3, 6}, ckCells(2, 7)); err != nil {
		t.Fatalf("흑 이동 실패: %v", err)
	}
	if g.Phase != CKPhaseGameOver || g.Winner != CKBlack || g.EndReason != "no_moves" {
		t.Fatalf("phase=%v winner=%v reason=%v, want game_over/black/no_moves", g.Phase, g.Winner, g.EndReason)
	}
	if _, white := ckCount(&g.Board); white != 1 {
		t.Fatalf("백 말 %d개, want 1 (말이 남은 채로 진다)", white)
	}
}

// TestCKDrawAfter80QuietMoves 잡기도 말의 이동도 없이 80수가 지나면 무승부
func TestCKDrawAfter80QuietMoves(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{7, 0, CKBlackKing},
		ckPiece{0, 7, CKWhiteKing},
	)

	blackAt, whiteAt := CKCell{7, 0}, CKCell{0, 7}
	blackAlt, whiteAlt := CKCell{6, 1}, CKCell{1, 6}
	for i := 0; i < CKDrawAt; i++ {
		if g.Phase != CKPhasePlay {
			t.Fatalf("%d수째에 이미 끝났다 (reason=%v)", i, g.EndReason)
		}
		if g.QuietMoves != i {
			t.Fatalf("%d수째 quietMoves = %d", i, g.QuietMoves)
		}
		var err error
		if i%2 == 0 {
			_, err = g.Move(CKBlack, blackAt, []CKCell{blackAlt})
			blackAt, blackAlt = blackAlt, blackAt
		} else {
			_, err = g.Move(CKWhite, whiteAt, []CKCell{whiteAlt})
			whiteAt, whiteAlt = whiteAlt, whiteAt
		}
		if err != nil {
			t.Fatalf("%d수째 실패: %v", i, err)
		}
	}

	if g.Phase != CKPhaseGameOver || g.Winner != "" || g.EndReason != "draw" {
		t.Fatalf("phase=%v winner=%q reason=%v, want game_over/무승부/draw", g.Phase, g.Winner, g.EndReason)
	}
	if g.MoveCount != CKDrawAt || g.QuietMoves != CKDrawAt {
		t.Fatalf("moveCount=%d quiet=%d, want %d", g.MoveCount, g.QuietMoves, CKDrawAt)
	}
	if g.CurrentColor != "" {
		t.Fatalf("종료 후 currentColor = %v, want 빈 값", g.CurrentColor)
	}
}

// TestCKQuietCounterResets 말의 이동과 잡기는 조용한 수 계수를 되돌린다
func TestCKQuietCounterResets(t *testing.T) {
	g := newCKGameWithBoard(t, CKBlack,
		ckPiece{7, 0, CKBlackKing},
		ckPiece{6, 5, CKBlackMan},
		ckPiece{0, 7, CKWhiteKing},
		ckPiece{2, 1, CKWhiteKing},
	)
	g.QuietMoves = 40

	// 킹 이동은 계수를 올린다
	if _, err := g.Move(CKBlack, CKCell{7, 0}, ckCells(6, 1)); err != nil {
		t.Fatalf("킹 이동 실패: %v", err)
	}
	if _, err := g.Move(CKWhite, CKCell{0, 7}, ckCells(1, 6)); err != nil {
		t.Fatalf("킹 이동 실패: %v", err)
	}
	if g.QuietMoves != 42 {
		t.Fatalf("킹 이동 뒤 quiet = %d, want 42", g.QuietMoves)
	}

	// 말의 이동은 0 으로 되돌린다
	if _, err := g.Move(CKBlack, CKCell{6, 5}, ckCells(5, 4)); err != nil {
		t.Fatalf("말 이동 실패: %v", err)
	}
	if g.QuietMoves != 0 {
		t.Fatalf("말 이동 뒤 quiet = %d, want 0", g.QuietMoves)
	}

	// 킹의 잡기도 0 으로 되돌린다
	g = newCKGameWithBoard(t, CKBlack,
		ckPiece{3, 2, CKBlackKing},
		ckPiece{4, 3, CKWhiteKing},
		ckPiece{0, 7, CKWhiteKing},
	)
	g.QuietMoves = 79
	if _, err := g.Move(CKBlack, CKCell{3, 2}, ckCells(5, 4)); err != nil {
		t.Fatalf("킹 잡기 실패: %v", err)
	}
	if g.QuietMoves != 0 || g.Phase != CKPhasePlay {
		t.Fatalf("킹 잡기 뒤 quiet=%d phase=%v, want 0/play", g.QuietMoves, g.Phase)
	}
}

// TestCKRejectsMovesNotInLegalList legalMoves 에 없는 from·path 는 모두 거부되고 상태가 그대로다
func TestCKRejectsMovesNotInLegalList(t *testing.T) {
	g := newStartedCKGame(t)
	before := g.Board

	cases := []struct {
		name  string
		color CKColor
		from  CKCell
		path  []CKCell
	}{
		{"차례 아님", CKWhite, CKCell{2, 1}, ckCells(3, 0)},
		{"빈 path", CKBlack, CKCell{5, 0}, []CKCell{}},
		{"nil path", CKBlack, CKCell{5, 0}, nil},
		{"빈칸에서 출발", CKBlack, CKCell{4, 1}, ckCells(3, 0)},
		{"상대 말을 움직임", CKBlack, CKCell{2, 1}, ckCells(3, 0)},
		{"뒤로 이동", CKBlack, CKCell{5, 0}, ckCells(6, 1)},
		{"옆으로 이동", CKBlack, CKCell{5, 0}, ckCells(5, 2)},
		{"두 칸 이동", CKBlack, CKCell{5, 0}, ckCells(3, 2)},
		{"막힌 말", CKBlack, CKCell{6, 1}, ckCells(5, 0)},
		{"판 밖", CKBlack, CKCell{5, 0}, ckCells(4, -1)},
		{"판 밖에서 출발", CKBlack, CKCell{8, 1}, ckCells(7, 0)},
		{"path 가 더 길다", CKBlack, CKCell{5, 0}, ckCells(4, 1, 3, 2)},
	}
	for _, tc := range cases {
		if _, err := g.Move(tc.color, tc.from, tc.path); err == nil {
			t.Fatalf("%s: 에러가 없다", tc.name)
		}
		if g.Board != before || g.MoveCount != 0 || g.CurrentColor != CKBlack || g.LastMove != nil {
			t.Fatalf("%s: 거부된 수가 상태를 바꿨다", tc.name)
		}
	}

	// 열거된 수는 모두 통과한다 (검증과 열거가 같은 함수)
	for _, m := range g.LegalMoves() {
		clone := *g
		if _, err := clone.Move(CKBlack, m.From, m.Path); err != nil {
			t.Fatalf("열거된 수 %+v 가 거부됐다: %v", m, err)
		}
	}
}

// TestCKMovesMarshalAsArrays path·captures 는 항상 배열로 실린다 (null 금지)
func TestCKMovesMarshalAsArrays(t *testing.T) {
	g := newStartedCKGame(t)
	raw, err := json.Marshal(g.LegalMoves())
	if err != nil {
		t.Fatalf("marshal 실패: %v", err)
	}
	if strings.Contains(string(raw), "null") {
		t.Fatalf("합법 수 JSON 에 null 이 있다: %s", raw)
	}
	if !strings.Contains(string(raw), `"captures":[]`) {
		t.Fatalf("일반 이동의 captures 가 빈 배열이 아니다: %s", raw)
	}

	// 둘 수 없는 자리도 빈 배열
	var empty ckBoard
	raw, _ = json.Marshal(ckLegalMoves(&empty, CKBlack))
	if string(raw) != "[]" {
		t.Fatalf("수가 없는 판의 합법 수 JSON = %s, want []", raw)
	}
}

// ==================== 봇 품질 ====================

// ckPlayout 자가 대국 한 판의 결과
type ckPlayout struct {
	finished bool
	winner   CKColor
	reason   string
	moves    int           // 양쪽 합
	botMoves int           // 탐색 봇이 고른 수 (수가 하나뿐인 차례 포함)
	botTime  time.Duration // 탐색 봇이 쓴 시간 합
	slowest  time.Duration // 가장 오래 걸린 한 수
	shallow  int           // 노드 예산에 걸려 최대 깊이까지 못 읽은 수
	black    int           // 끝났을 때 남은 흑 말 수
	white    int           // 끝났을 때 남은 백 말 수
	err      error
}

// ckSelfPlay 한 판을 끝까지 둔다. botSide 가 "" 이면 양쪽 모두 탐색 봇,
// 아니면 그 색만 탐색 봇이고 상대는 무작위 합법 수를 둔다.
// 고루틴에서 부르므로 t 를 쓰지 않고 오류를 결과에 담는다.
func ckSelfPlay(seed int64, botSide CKColor) ckPlayout {
	rng := rand.New(rand.NewSource(seed))
	g := NewCKGame("selfplay")
	g.AddPlayer("흑말")
	g.AddPlayer("백말")
	if err := g.Start(); err != nil {
		return ckPlayout{err: err}
	}

	var out ckPlayout
	for g.Phase == CKPhasePlay && g.MoveCount < 2000 {
		color := g.CurrentColor
		var move CKMove
		if botSide == "" || botSide == color {
			start := time.Now()
			chosen, depth, ok := ckSearchMove(&g.Board, color, g.QuietMoves, rng)
			elapsed := time.Since(start)
			if !ok {
				out.err = fmt.Errorf("%v 차례인데 둘 수가 없다 (종료 판정 누락)", color)
				return out
			}
			move = chosen
			out.botMoves++
			out.botTime += elapsed
			if elapsed > out.slowest {
				out.slowest = elapsed
			}
			if depth > 0 && depth < ckBotMaxDepth {
				out.shallow++
			}
		} else {
			legal := ckLegalMoves(&g.Board, color)
			if len(legal) == 0 {
				out.err = fmt.Errorf("%v 차례인데 둘 수가 없다 (종료 판정 누락)", color)
				return out
			}
			move = legal[rng.Intn(len(legal))]
		}
		if _, err := g.Move(color, move.From, move.Path); err != nil {
			out.err = fmt.Errorf("불법 수 %+v: %v", move, err)
			return out
		}
	}
	out.finished = g.Phase == CKPhaseGameOver
	out.winner, out.reason, out.moves = g.Winner, g.EndReason, g.MoveCount
	out.black, out.white = ckCount(&g.Board)
	return out
}

// ckSelfPlayMany 여러 판을 나눠 돌린다 (판마다 씨앗이 달라 결과는 실행마다 같다).
// botSideOf 가 판 번호로 탐색 봇의 색을 정한다.
func ckSelfPlayMany(games int, seed int64, botSideOf func(i int) CKColor) []ckPlayout {
	workers := min(runtime.NumCPU(), 8)
	results := make([]ckPlayout, games)
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = ckSelfPlay(seed+int64(i), botSideOf(i))
			}
		}()
	}
	for i := 0; i < games; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

// TestCKBotVsBotStats 탐색 봇끼리 100판: 완주율·평균 수·승패무 분포·한 수 계산 시간
func TestCKBotVsBotStats(t *testing.T) {
	const games = 100
	results := ckSelfPlayMany(games, 20261222, func(int) CKColor { return "" })

	finished, totalMoves, blackWins, whiteWins, draws := 0, 0, 0, 0, 0
	decisiveMoves, drawMoves, evenDraws := 0, 0, 0
	reasons := map[string]int{}
	botMoves, shallow := 0, 0
	var botTime, slowest time.Duration
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("%d번째 판: %v", i, r.err)
		}
		botMoves += r.botMoves
		botTime += r.botTime
		shallow += r.shallow
		if r.slowest > slowest {
			slowest = r.slowest
		}
		if !r.finished {
			continue
		}
		finished++
		totalMoves += r.moves
		reasons[r.reason]++
		switch r.winner {
		case CKBlack:
			blackWins++
			decisiveMoves += r.moves
		case CKWhite:
			whiteWins++
			decisiveMoves += r.moves
		default:
			draws++
			drawMoves += r.moves
			if r.black == r.white {
				evenDraws++
			}
		}
	}

	t.Logf("봇끼리 %d판: 완주 %d판, 평균 %.1f수 (승부 난 판 %.1f수 · 무승부 %.1f수)",
		games, finished, float64(totalMoves)/float64(max(finished, 1)),
		float64(decisiveMoves)/float64(max(blackWins+whiteWins, 1)), float64(drawMoves)/float64(max(draws, 1)))
	t.Logf("흑 승 %d · 백 승 %d · 무승부 %d (그중 남은 말 수가 같은 판 %d), 사유 %v",
		blackWins, whiteWins, draws, evenDraws, reasons)
	t.Logf("한 수 평균 계산 시간 %v, 가장 느린 수 %v, 최대 깊이 미달 %.1f%% (탐색 %d수)",
		botTime/time.Duration(max(botMoves, 1)), slowest, 100*float64(shallow)/float64(max(botMoves, 1)), botMoves)

	if finished != games {
		t.Fatalf("완주 %d/%d판", finished, games)
	}
	if draws == games {
		t.Fatal("봇끼리 전부 무승부다 (80수 규칙에만 걸린다)")
	}
}

// TestCKBotBeatsRandom 무작위 합법 수 봇 상대 100판 (흑·백 50판씩): 승률 95% 이상
func TestCKBotBeatsRandom(t *testing.T) {
	const games = 100
	sideOf := func(i int) CKColor {
		if i%2 == 1 {
			return CKWhite
		}
		return CKBlack
	}
	results := ckSelfPlayMany(games, 7000, sideOf)

	wins, losses, draws, totalMoves := 0, 0, 0, 0
	botMoves := 0
	var botTime time.Duration
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("%d번째 판: %v", i, r.err)
		}
		if !r.finished {
			t.Fatalf("%d번째 판이 끝나지 않았다", i)
		}
		botMoves += r.botMoves
		botTime += r.botTime
		totalMoves += r.moves
		switch r.winner {
		case sideOf(i):
			wins++
		case "":
			draws++
		default:
			losses++
		}
	}

	t.Logf("무작위 봇 상대 %d판: 승 %d · 패 %d · 무 %d, 평균 %.1f수, 한 수 평균 계산 시간 %v",
		games, wins, losses, draws, float64(totalMoves)/games, botTime/time.Duration(max(botMoves, 1)))

	if wins < games*95/100 {
		t.Fatalf("무작위 봇 상대 승률 %d%%, want 95%% 이상", wins*100/games)
	}
}

// TestCKBrainDecide brain 은 내 차례의 스냅샷에만 합법 수로 답한다
func TestCKBrainDecide(t *testing.T) {
	g := newStartedCKGame(t)
	brain := newCKBrain(rand.New(rand.NewSource(1)))

	board := make([][]int, CKBoardSize)
	for r := range board {
		board[r] = append([]int{}, g.Board[r][:]...)
	}
	state := CKGameStatePayload{
		YourColor:    CKBlack,
		CurrentColor: CKBlack,
		Board:        board,
		LegalMoves:   g.LegalMoves(),
	}

	reply := brain.decide(CKMessage{Type: CKMsgGameState, Payload: state})
	if reply == nil || reply.Type != CKMsgMove {
		t.Fatalf("내 차례인데 응답이 없다: %+v", reply)
	}
	payload := reply.Payload.(CKMovePayload)
	if ckFindMove(g.LegalMoves(), payload.From, payload.Path) == nil {
		t.Fatalf("brain 이 합법 수가 아닌 수를 골랐다: %+v", payload)
	}

	state.YourColor = CKWhite
	if reply := brain.decide(CKMessage{Type: CKMsgGameState, Payload: state}); reply != nil {
		t.Fatalf("내 차례가 아닌데 응답했다: %+v", reply)
	}
	if reply := brain.decide(CKMessage{Type: CKMsgEvent, Payload: state}); reply != nil {
		t.Fatalf("스냅샷이 아닌 메시지에 응답했다: %+v", reply)
	}
}
