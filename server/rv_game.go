package server

import (
	"errors"
	"time"
)

// NewRVGame 로비 상태의 새 게임
func NewRVGame(id string) *RVGame {
	return &RVGame{
		ID:          id,
		Names:       map[RVColor]string{},
		Phase:       RVPhaseLobby,
		LastFlipped: []RVCell{},
	}
}

// AddPlayer 입장. 먼저 온 사람이 흑(선공). 봇전은 사람이 먼저 앉으므로 사람이 흑.
func (g *RVGame) AddPlayer(name string) (RVColor, error) {
	if g.Phase != RVPhaseLobby {
		return "", errors.New("이미 시작된 게임입니다")
	}
	if _, ok := g.Names[RVBlack]; !ok {
		g.Names[RVBlack] = name
		return RVBlack, nil
	}
	if _, ok := g.Names[RVWhite]; !ok {
		g.Names[RVWhite] = name
		return RVWhite, nil
	}
	return "", errors.New("자리가 없습니다")
}

// IsReady 게임 시작 준비 확인
func (g *RVGame) IsReady() bool {
	return len(g.Names) == 2
}

// Start 가운데 네 칸에 돌을 놓고 흑 선공으로 시작한다
func (g *RVGame) Start() error {
	if !g.IsReady() {
		return errors.New("시작할 수 없습니다 (2명 필요)")
	}
	g.Board = rvInitialBoard()
	g.MoveCount = 0
	g.LastMove = nil
	g.LastFlipped = []RVCell{}
	g.LastPassed = ""
	g.CurrentColor = RVBlack
	g.Phase = RVPhasePlay
	g.Ready = true
	g.StartedAt = time.Now()
	return nil
}

// rvInitialBoard 시작 배치: [3][3]=백, [3][4]=흑, [4][3]=흑, [4][4]=백
func rvInitialBoard() RVBoard {
	var b RVBoard
	b[3][3] = 2
	b[3][4] = 1
	b[4][3] = 1
	b[4][4] = 2
	return b
}

// rvStone 색 → 판 값 (1 흑, 2 백)
func rvStone(color RVColor) int {
	if color == RVBlack {
		return 1
	}
	return 2
}

// rvColorOf 판 값 → 색
func rvColorOf(stone int) RVColor {
	if stone == 1 {
		return RVBlack
	}
	return RVWhite
}

func rvInBoard(row, col int) bool {
	return row >= 0 && row < RVBoardSize && col >= 0 && col < RVBoardSize
}

// rvDirs 여덟 방향
var rvDirs = [8][2]int{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}

// rvFlips (row,col) 에 stone 을 놓으면 뒤집히는 칸들. 둘 수 없는 칸이면 빈 슬라이스.
// 한 방향으로 상대 돌이 이어지다가 내 돌로 막혀야 그 사이가 뒤집힌다.
func rvFlips(board *RVBoard, row, col, stone int) []RVCell {
	flips := []RVCell{}
	if !rvInBoard(row, col) || board[row][col] != 0 {
		return flips
	}
	opp := 3 - stone
	for _, dir := range rvDirs {
		r, c := row+dir[0], col+dir[1]
		run := 0
		for rvInBoard(r, c) && board[r][c] == opp {
			run++
			r, c = r+dir[0], c+dir[1]
		}
		if run == 0 || !rvInBoard(r, c) || board[r][c] != stone {
			continue
		}
		for i := 1; i <= run; i++ {
			flips = append(flips, RVCell{Row: row + dir[0]*i, Col: col + dir[1]*i})
		}
	}
	return flips
}

// rvLegalMoves stone 이 둘 수 있는 칸 전부 (행 우선 순서). 없으면 빈 슬라이스.
// 서버 검증·스냅샷·봇이 모두 이 함수를 쓴다.
func rvLegalMoves(board *RVBoard, stone int) []RVCell {
	moves := []RVCell{}
	for r := 0; r < RVBoardSize; r++ {
		for c := 0; c < RVBoardSize; c++ {
			if board[r][c] != 0 {
				continue
			}
			if len(rvFlips(board, r, c, stone)) > 0 {
				moves = append(moves, RVCell{Row: r, Col: c})
			}
		}
	}
	return moves
}

// rvHasMove stone 에게 둘 곳이 하나라도 있는지
func rvHasMove(board *RVBoard, stone int) bool {
	for r := 0; r < RVBoardSize; r++ {
		for c := 0; c < RVBoardSize; c++ {
			if board[r][c] == 0 && len(rvFlips(board, r, c, stone)) > 0 {
				return true
			}
		}
	}
	return false
}

// rvApply 돌을 놓고 끼인 돌을 뒤집은 새 판을 돌려준다 (원본은 그대로).
// flips 는 rvFlips 의 결과여야 한다.
func rvApply(board RVBoard, row, col, stone int, flips []RVCell) RVBoard {
	board[row][col] = stone
	for _, f := range flips {
		board[f.Row][f.Col] = stone
	}
	return board
}

// rvCount 판 위의 흑·백 돌 수
func rvCount(board *RVBoard) (black, white int) {
	for r := 0; r < RVBoardSize; r++ {
		for c := 0; c < RVBoardSize; c++ {
			switch board[r][c] {
			case 1:
				black++
			case 2:
				white++
			}
		}
	}
	return black, white
}

// LegalMoves 지금 둘 색이 둘 수 있는 칸. 진행 중이 아니면 빈 슬라이스.
func (g *RVGame) LegalMoves() []RVCell {
	if g.Phase != RVPhasePlay || g.CurrentColor == "" {
		return []RVCell{}
	}
	return rvLegalMoves(&g.Board, rvStone(g.CurrentColor))
}

// Place 돌을 놓는다. 끼인 상대 돌을 전부 뒤집는다.
// 상대에게 둘 곳이 없으면 자동으로 패스시켜 차례가 돌아오고 (LastPassed 에 기록),
// 양쪽 다 둘 곳이 없으면 돌 수로 승패를 가린다.
// 게임이 끝나면 CurrentColor 를 비워 어느 쪽 차례도 아니게 한다.
func (g *RVGame) Place(color RVColor, row, col int) error {
	if g.Phase != RVPhasePlay {
		return errors.New("지금은 돌을 놓을 수 없습니다")
	}
	if color != g.CurrentColor {
		return errors.New("당신의 차례가 아닙니다")
	}
	if !rvInBoard(row, col) {
		return errors.New("판 밖에는 돌을 놓을 수 없습니다")
	}
	if g.Board[row][col] != 0 {
		return errors.New("이미 돌이 있는 칸입니다")
	}
	stone := rvStone(color)
	flips := rvFlips(&g.Board, row, col, stone)
	if len(flips) == 0 {
		return errors.New("뒤집을 돌이 없는 칸에는 놓을 수 없습니다")
	}

	g.Board = rvApply(g.Board, row, col, stone, flips)
	g.MoveCount++
	g.LastMove = &RVCell{Row: row, Col: col}
	g.LastFlipped = flips
	g.LastPassed = ""

	opp := rvOther(color)
	switch {
	case rvHasMove(&g.Board, rvStone(opp)):
		g.CurrentColor = opp
	case rvHasMove(&g.Board, stone):
		// 상대는 둘 곳이 없다 — 자동 패스, 차례가 돌아온다
		g.LastPassed = opp
		g.CurrentColor = color
	default:
		g.finishByCount()
	}
	return nil
}

// finishByCount 양쪽 다 둘 곳이 없을 때: 돌이 많은 쪽 승리, 같으면 무승부
func (g *RVGame) finishByCount() {
	black, white := rvCount(&g.Board)
	switch {
	case black > white:
		g.Winner = RVBlack
		g.EndReason = "count"
	case white > black:
		g.Winner = RVWhite
		g.EndReason = "count"
	default:
		g.Winner = ""
		g.EndReason = "draw"
	}
	g.Phase = RVPhaseGameOver
	g.CurrentColor = ""
}
