package server

import (
	"errors"
	"time"
)

// NewSMGame 로비 상태의 새 게임
func NewSMGame(id string) *SMGame {
	return &SMGame{
		ID:    id,
		Names: map[SMColor]string{},
		Phase: SMPhaseLobby,
	}
}

// AddPlayer 입장. 먼저 온 사람이 빨강(선공). 봇전은 사람이 먼저 앉으므로 사람이 빨강.
func (g *SMGame) AddPlayer(name string) (SMColor, error) {
	if g.Phase != SMPhaseLobby {
		return "", errors.New("이미 시작된 게임입니다")
	}
	if _, ok := g.Names[SMRed]; !ok {
		g.Names[SMRed] = name
		return SMRed, nil
	}
	if _, ok := g.Names[SMYellow]; !ok {
		g.Names[SMYellow] = name
		return SMYellow, nil
	}
	return "", errors.New("자리가 없습니다")
}

// IsReady 게임 시작 준비 확인
func (g *SMGame) IsReady() bool {
	return len(g.Names) == 2
}

// Start 빨강 선공으로 플레이를 시작한다
func (g *SMGame) Start() error {
	if !g.IsReady() {
		return errors.New("시작할 수 없습니다 (2명 필요)")
	}
	g.CurrentColor = SMRed
	g.Phase = SMPhasePlay
	g.Ready = true
	g.StartedAt = time.Now()
	return nil
}

// smStone 색 → 판 값 (1 빨강, 2 노랑)
func smStone(color SMColor) int {
	if color == SMRed {
		return 1
	}
	return 2
}

func smInBoard(row, col int) bool {
	return row >= 0 && row < SMRows && col >= 0 && col < SMCols
}

// smDropRow col 줄에 돌을 떨어뜨리면 놓이는 칸의 row (가장 아래 빈칸).
// 줄 번호가 판 밖이거나 줄이 가득 찼으면 -1.
func smDropRow(board *SMBoard, col int) int {
	if col < 0 || col >= SMCols {
		return -1
	}
	for row := SMRows - 1; row >= 0; row-- {
		if board[row][col] == 0 {
			return row
		}
	}
	return -1
}

// smLegalCols 돌을 떨어뜨릴 수 있는 줄 (오름차순). 없으면 빈 슬라이스, nil 아님.
// 서버 검증과 봇이 같은 열거를 쓴다.
func smLegalCols(board *SMBoard) []int {
	cols := make([]int, 0, SMCols)
	for col := 0; col < SMCols; col++ {
		if board[0][col] == 0 {
			cols = append(cols, col)
		}
	}
	return cols
}

// LegalCols 지금 둘 수 있는 줄. 진행 중이 아니면 빈 슬라이스.
func (g *SMGame) LegalCols() []int {
	if g.Phase != SMPhasePlay {
		return []int{}
	}
	return smLegalCols(&g.Board)
}

// smDirs 연속 판정 4방향 (가로·세로·대각 2)
var smDirs = [4][2]int{{0, 1}, {1, 0}, {1, 1}, {1, -1}}

// smRunLine (row,col) 돌을 지나는 dir 방향의 연속 동색 돌 좌표 (양끝까지 확장)
func smRunLine(board *SMBoard, row, col int, dir [2]int) []SMCell {
	stone := board[row][col]

	// 역방향으로 연속 구간의 시작을 찾은 뒤 순방향으로 수집한다
	r, c := row, col
	for smInBoard(r-dir[0], c-dir[1]) && board[r-dir[0]][c-dir[1]] == stone {
		r, c = r-dir[0], c-dir[1]
	}
	line := []SMCell{}
	for smInBoard(r, c) && board[r][c] == stone {
		line = append(line, SMCell{Row: r, Col: c})
		r, c = r+dir[0], c+dir[1]
	}
	return line
}

// smWinLine 마지막 돌 (row,col) 로 넷 이상이 이어졌으면 그 좌표들, 아니면 nil.
// 다섯 이상 이어져도 승리이며 연속 전체를 돌려준다.
func smWinLine(board *SMBoard, row, col int) []SMCell {
	for _, dir := range smDirs {
		if line := smRunLine(board, row, col, dir); len(line) >= SMConnect {
			return line
		}
	}
	return nil
}

// Drop col 줄에 돌을 떨어뜨린다. 넷 이상 이으면 즉시 승리, 42칸이 다 차면 무승부.
// 게임이 끝나면 CurrentColor 를 비워 어느 쪽 차례도 아니게 한다.
// 검증을 모두 통과한 뒤에만 상태를 바꾼다.
func (g *SMGame) Drop(color SMColor, col int) error {
	if g.Phase != SMPhasePlay {
		return errors.New("지금은 돌을 놓을 수 없습니다")
	}
	if color != g.CurrentColor {
		return errors.New("상대 차례입니다")
	}
	if col < 0 || col >= SMCols {
		return errors.New("판 밖에는 돌을 놓을 수 없습니다")
	}
	row := smDropRow(&g.Board, col)
	if row < 0 {
		return errors.New("가득 찬 줄에는 돌을 놓을 수 없습니다")
	}

	g.Board[row][col] = smStone(color)
	g.MoveCount++
	g.LastMove = &SMCell{Row: row, Col: col}

	if line := smWinLine(&g.Board, row, col); line != nil {
		g.Winner = color
		g.EndReason = "four"
		g.WinLine = line
		g.Phase = SMPhaseGameOver
		g.CurrentColor = ""
		return nil
	}

	if g.MoveCount >= SMMaxMoves {
		g.Winner = ""
		g.EndReason = "draw"
		g.WinLine = []SMCell{}
		g.Phase = SMPhaseGameOver
		g.CurrentColor = ""
		return nil
	}

	g.CurrentColor = smOther(color)
	return nil
}
