package server

import (
	"errors"
	"time"
)

// NewCKGame 로비 상태의 새 게임
func NewCKGame(id string) *CKGame {
	return &CKGame{
		ID:    id,
		Names: map[CKColor]string{},
		Phase: CKPhaseLobby,
	}
}

// AddPlayer 입장. 먼저 온 사람이 흑(선공). 봇전은 사람이 먼저 앉으므로 사람이 흑.
func (g *CKGame) AddPlayer(name string) (CKColor, error) {
	if g.Phase != CKPhaseLobby {
		return "", errors.New("이미 시작된 게임입니다")
	}
	if _, ok := g.Names[CKBlack]; !ok {
		g.Names[CKBlack] = name
		return CKBlack, nil
	}
	if _, ok := g.Names[CKWhite]; !ok {
		g.Names[CKWhite] = name
		return CKWhite, nil
	}
	return "", errors.New("자리가 없습니다")
}

// IsReady 게임 시작 준비 확인
func (g *CKGame) IsReady() bool {
	return len(g.Names) == 2
}

// Start 말을 놓고 흑 선공으로 플레이를 시작한다
func (g *CKGame) Start() error {
	if !g.IsReady() {
		return errors.New("시작할 수 없습니다 (2명 필요)")
	}
	g.Board = ckInitialBoard()
	g.MoveCount = 0
	g.QuietMoves = 0
	g.LastMove = nil
	g.CurrentColor = CKBlack
	g.Phase = CKPhasePlay
	g.Ready = true
	g.StartedAt = time.Now()
	return nil
}

// ckInitialBoard 시작 배치: 백은 row 0~2, 흑은 row 5~7 의 어두운 칸 12개씩
func ckInitialBoard() ckBoard {
	var b ckBoard
	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			if (r+c)%2 == 0 {
				continue
			}
			switch {
			case r <= 2:
				b[r][c] = CKWhiteMan
			case r >= 5:
				b[r][c] = CKBlackMan
			}
		}
	}
	return b
}

// ==================== 판 읽기 ====================

func ckInBoard(row, col int) bool {
	return row >= 0 && row < CKBoardSize && col >= 0 && col < CKBoardSize
}

// ckPieceColor 칸 값의 색. 빈칸은 "".
func ckPieceColor(piece int) CKColor {
	switch piece {
	case CKBlackMan, CKBlackKing:
		return CKBlack
	case CKWhiteMan, CKWhiteKing:
		return CKWhite
	}
	return ""
}

func ckIsKing(piece int) bool {
	return piece == CKBlackKing || piece == CKWhiteKing
}

// ckCrownRow 말이 닿으면 킹이 되는 맞은편 끝 줄
func ckCrownRow(color CKColor) int {
	if color == CKBlack {
		return 0
	}
	return CKBoardSize - 1
}

// 움직일 수 있는 방향. 흑 말은 위로(row 감소), 백 말은 아래로(row 증가), 킹은 네 방향.
var (
	ckDirsBlackMan = [][2]int{{-1, -1}, {-1, 1}}
	ckDirsWhiteMan = [][2]int{{1, -1}, {1, 1}}
	ckDirsKing     = [][2]int{{-1, -1}, {-1, 1}, {1, -1}, {1, 1}}
)

func ckDirs(piece int) [][2]int {
	switch piece {
	case CKBlackMan:
		return ckDirsBlackMan
	case CKWhiteMan:
		return ckDirsWhiteMan
	}
	return ckDirsKing
}

// ckCount 색별 남은 말 수 (킹 포함)
func ckCount(b *ckBoard) (black, white int) {
	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			switch ckPieceColor(b[r][c]) {
			case CKBlack:
				black++
			case CKWhite:
				white++
			}
		}
	}
	return black, white
}

// ==================== 합법 수 열거 ====================

// ckPos 열거용 칸 좌표 (작게 담아 탐색 중 힙 할당을 없앤다)
type ckPos struct {
	r, c int8
}

func (p ckPos) cell() CKCell {
	return CKCell{Row: int(p.r), Col: int(p.c)}
}

// 한 수에 잡을 수 있는 말은 상대 말 수(12)를 넘지 못한다
const ckMaxJumps = 12

// ckGenBuf 열거 버퍼 크기. 일반 이동은 많아야 킹 12개 × 4방향 = 48가지다.
// 갈림길이 많은 잡기로 이보다 늘어나면 append 가 알아서 키운다.
const ckGenBuf = 48

// ckSeq 완전한 수 하나의 내부 표현. path[:n] 이 착지 칸, 잡는 수면 caps[:n] 이 잡히는 칸이다.
type ckSeq struct {
	from ckPos
	n    int8
	jump bool
	path [ckMaxJumps]ckPos
	caps [ckMaxJumps]ckPos
}

// move 와이어 형식으로 옮긴다. Path·Captures 는 nil 이 아니다.
func (s *ckSeq) move() CKMove {
	m := CKMove{
		From:     s.from.cell(),
		Path:     make([]CKCell, 0, int(s.n)),
		Captures: []CKCell{},
	}
	for i := 0; i < int(s.n); i++ {
		m.Path = append(m.Path, s.path[i].cell())
		if s.jump {
			m.Captures = append(m.Captures, s.caps[i].cell())
		}
	}
	return m
}

// matches from·path 가 이 수와 정확히 같은지
func (s *ckSeq) matches(from CKCell, path []CKCell) bool {
	if s.from.cell() != from || int(s.n) != len(path) {
		return false
	}
	for i := range path {
		if s.path[i].cell() != path[i] {
			return false
		}
	}
	return true
}

// ckGenerate color 가 둘 수 있는 완전한 수 전부를 out 에 담아 돌려준다.
// 검증·스냅샷(legalMoves)·봇이 모두 이 함수 하나를 쓴다.
//   - 잡을 수 있는 수가 하나라도 있으면 잡는 수만 돌려준다 (잡기 강제).
//   - 연속 잡기는 더 잡을 수 없을 때까지 간 수만 싣는다. 갈림길마다 수가 따로 나온다.
//   - 말이 잡는 도중 맞은편 끝 줄에 닿으면 킹이 되고 그 수는 거기서 끝난다.
//   - 잡힌 말은 열거 중 바로 판에서 들어내므로 한 수 안에서 두 번 잡히지 않는다.
//
// 판은 열거 중 잠깐 바뀌었다가 되돌아온다.
func ckGenerate(b *ckBoard, color CKColor, out []ckSeq) []ckSeq {
	out = out[:0]

	var cur ckSeq
	cur.jump = true
	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			piece := b[r][c]
			if piece == CKEmpty || ckPieceColor(piece) != color {
				continue
			}
			// 움직이는 말은 출발 칸을 비우고 열거한다 (킹이 돌아서 출발 칸에 다시 내려앉을 수 있다)
			b[r][c] = CKEmpty
			cur.from = ckPos{int8(r), int8(c)}
			cur.n = 0
			out = ckGenerateJumps(b, piece, color, r, c, &cur, out)
			b[r][c] = piece
		}
	}
	if len(out) > 0 {
		return out
	}

	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			piece := b[r][c]
			if piece == CKEmpty || ckPieceColor(piece) != color {
				continue
			}
			for _, d := range ckDirs(piece) {
				nr, nc := r+d[0], c+d[1]
				if !ckInBoard(nr, nc) || b[nr][nc] != CKEmpty {
					continue
				}
				step := ckSeq{from: ckPos{int8(r), int8(c)}, n: 1}
				step.path[0] = ckPos{int8(nr), int8(nc)}
				out = append(out, step)
			}
		}
	}
	return out
}

// ckGenerateJumps (r,c) 에 선 piece 의 잡기를 끝까지 따라가며 완결된 수를 out 에 모은다.
// cur 는 지금까지의 착지 칸·잡힌 칸. 판과 cur.n 은 되돌려 놓는다.
func ckGenerateJumps(b *ckBoard, piece int, color CKColor, r, c int, cur *ckSeq, out []ckSeq) []ckSeq {
	n := cur.n
	found := false
	for _, d := range ckDirs(piece) {
		mr, mc := r+d[0], c+d[1]
		lr, lc := r+2*d[0], c+2*d[1]
		if !ckInBoard(lr, lc) || b[lr][lc] != CKEmpty {
			continue
		}
		victim := b[mr][mc]
		if victim == CKEmpty || ckPieceColor(victim) == color {
			continue
		}
		found = true

		cur.path[n] = ckPos{int8(lr), int8(lc)}
		cur.caps[n] = ckPos{int8(mr), int8(mc)}
		cur.n = n + 1

		// 잡는 도중 승격하면 그 수는 거기서 끝난다
		if !ckIsKing(piece) && lr == ckCrownRow(color) {
			out = append(out, *cur)
			cur.n = n
			continue
		}

		b[mr][mc] = CKEmpty
		out = ckGenerateJumps(b, piece, color, lr, lc, cur, out)
		b[mr][mc] = victim
		cur.n = n
	}
	if !found && n > 0 {
		out = append(out, *cur)
	}
	return out
}

// ckLegalMoves ckGenerate 의 결과를 와이어 형식으로 옮긴 것.
// 돌려주는 슬라이스와 각 수의 Path·Captures 는 nil 이 아니다.
func ckLegalMoves(b *ckBoard, color CKColor) []CKMove {
	var buf [ckGenBuf]ckSeq
	seqs := ckGenerate(b, color, buf[:0])
	moves := make([]CKMove, 0, len(seqs))
	for i := range seqs {
		moves = append(moves, seqs[i].move())
	}
	return moves
}

// ckApply 합법 수를 판에 적용한다. 이 수로 킹이 됐으면 true.
// (합법 여부는 호출자가 ckGenerate 로 확인한다)
func ckApply(b *ckBoard, s *ckSeq) bool {
	piece := b[s.from.r][s.from.c]
	b[s.from.r][s.from.c] = CKEmpty
	if s.jump {
		for i := 0; i < int(s.n); i++ {
			b[s.caps[i].r][s.caps[i].c] = CKEmpty
		}
	}
	dest := s.path[s.n-1]
	crowned := false
	if !ckIsKing(piece) && int(dest.r) == ckCrownRow(ckPieceColor(piece)) {
		piece += 2 // 말 → 킹 (1→3, 2→4)
		crowned = true
	}
	b[dest.r][dest.c] = piece
	return crowned
}

// ckCopyMove Path·Captures 를 복사해 독립된 수로 만든다
func ckCopyMove(m CKMove) CKMove {
	return CKMove{
		From:     m.From,
		Path:     append([]CKCell{}, m.Path...),
		Captures: append([]CKCell{}, m.Captures...),
	}
}

// ckSamePath from·path 가 수 m 과 정확히 같은지
func ckSamePath(m CKMove, from CKCell, path []CKCell) bool {
	if m.From != from || len(m.Path) != len(path) {
		return false
	}
	for i := range path {
		if m.Path[i] != path[i] {
			return false
		}
	}
	return true
}

// ckHasCapture 수 목록이 잡는 수인지 (잡기 강제라 섞여 나오지 않는다)
func ckHasCapture(moves []CKMove) bool {
	return len(moves) > 0 && len(moves[0].Captures) > 0
}

// ==================== 게임 진행 ====================

// LegalMoves 지금 차례인 색이 둘 수 있는 완전한 수 전부. 진행 중이 아니면 빈 배열.
func (g *CKGame) LegalMoves() []CKMove {
	if g.Phase != CKPhasePlay {
		return []CKMove{}
	}
	return ckLegalMoves(&g.Board, g.CurrentColor)
}

// Move 수 하나를 둔다. from·path 가 합법 수 중 하나와 정확히 같아야 한다.
// 검증을 모두 통과한 뒤에만 상태를 바꾼다.
// 게임이 끝나면 CurrentColor 를 비워 어느 쪽 차례도 아니게 한다.
func (g *CKGame) Move(color CKColor, from CKCell, path []CKCell) (*CKMoveResult, error) {
	if g.Phase != CKPhasePlay {
		return nil, errors.New("지금은 말을 움직일 수 없습니다")
	}
	if color != g.CurrentColor {
		return nil, errors.New("당신의 차례가 아닙니다")
	}
	if len(path) == 0 {
		return nil, errors.New("움직일 칸을 고르지 않았습니다")
	}

	var buf [ckGenBuf]ckSeq
	legal := ckGenerate(&g.Board, color, buf[:0])
	var chosen *ckSeq
	for i := range legal {
		if legal[i].matches(from, path) {
			chosen = &legal[i]
			break
		}
	}
	if chosen == nil {
		if len(legal) > 0 && legal[0].jump {
			return nil, errors.New("잡을 수 있는 말이 있으면 끝까지 잡아야 합니다")
		}
		return nil, errors.New("둘 수 없는 수입니다")
	}

	move := chosen.move()
	wasKing := ckIsKing(g.Board[from.Row][from.Col])
	crowned := ckApply(&g.Board, chosen)

	g.MoveCount++
	last := ckCopyMove(move)
	g.LastMove = &last
	if len(move.Captures) > 0 || !wasKing {
		g.QuietMoves = 0
	} else {
		g.QuietMoves++
	}

	result := &CKMoveResult{Move: move, Captured: len(move.Captures), Crowned: crowned}

	opponent := ckOther(color)
	black, white := ckCount(&g.Board)
	opponentCount := white
	if opponent == CKBlack {
		opponentCount = black
	}

	switch {
	case opponentCount == 0:
		g.finish(color, "capture_all")
	case len(ckGenerate(&g.Board, opponent, buf[:0])) == 0:
		g.finish(color, "no_moves")
	case g.QuietMoves >= CKDrawAt:
		g.finish("", "draw")
	default:
		g.CurrentColor = opponent
	}
	return result, nil
}

// finish 게임 종료 처리. winner "" 는 무승부.
func (g *CKGame) finish(winner CKColor, reason string) {
	g.Winner = winner
	g.EndReason = reason
	g.Phase = CKPhaseGameOver
	g.CurrentColor = ""
}
