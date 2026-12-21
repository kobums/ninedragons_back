package server

import (
	"math/rand"
	"time"
)

// ==================== 리버시 연습봇 ====================

// rvBotState 봇이 쓰는 최소 스냅샷
type rvBotState struct {
	YourColor    string  `json:"yourColor"`
	CurrentColor string  `json:"currentColor"`
	Board        [][]int `json:"board"`
}

const (
	// rvBotDepth 중반 탐색 깊이 (내 수 + 상대 응수)
	rvBotDepth = 2
	// rvBotSolveEmpties 빈칸이 이 수 이하로 남으면 끝까지 읽어 돌 수 차이를 최대로 한다
	rvBotSolveEmpties = 8
	// rvBotJitter 중반 수 점수에 더하는 무작위 폭. 같은 판을 되풀이하지 않게 한다.
	// 둘 곳 하나 차이(rvMobilityWeight)보다 작아 판단을 뒤집지는 않는다.
	rvBotJitter = 6

	rvMobilityWeight = 10    // 둘 곳 하나 차이의 가치
	rvTerminalWeight = 10000 // 끝난 판의 돌 하나 차이 (어떤 형세 점수보다 크다)
	rvInf            = 1 << 30
)

// rvCellWeight 칸의 위치 가치. 귀 > 변 > 그 외, 귀 옆 칸(귀가 비었을 때)은 감점.
var rvCellWeight = [RVBoardSize][RVBoardSize]int{
	{120, -20, 20, 5, 5, 20, -20, 120},
	{-20, -40, -5, -5, -5, -5, -40, -20},
	{20, -5, 15, 3, 3, 15, -5, 20},
	{5, -5, 3, 3, 3, 3, -5, 5},
	{5, -5, 3, 3, 3, 3, -5, 5},
	{20, -5, 15, 3, 3, 15, -5, 20},
	{-20, -40, -5, -5, -5, -5, -40, -20},
	{120, -20, 20, 5, 5, 20, -20, 120},
}

// rvCornerNeighbors 귀와 그 옆 세 칸. 귀가 이미 차 있으면 옆 칸은 더 위험하지 않다.
var rvCornerNeighbors = [4]struct {
	corner RVCell
	near   [3]RVCell
}{
	{RVCell{0, 0}, [3]RVCell{{0, 1}, {1, 0}, {1, 1}}},
	{RVCell{0, 7}, [3]RVCell{{0, 6}, {1, 7}, {1, 6}}},
	{RVCell{7, 0}, [3]RVCell{{7, 1}, {6, 0}, {6, 1}}},
	{RVCell{7, 7}, [3]RVCell{{7, 6}, {6, 7}, {6, 6}}},
}

// rvBrain 내 차례마다 둘 곳을 전부 따져 가장 좋은 칸에 둔다.
// 중반: 2수 앞(내 수 + 상대 응수)까지 읽고 형세를 채점한다.
// 형세 = 위치 가치 + 둘 곳 수 차이 + 종반의 돌 수 차이.
// 종반: 빈칸이 rvBotSolveEmpties 이하면 끝까지 읽는다.
// 둘 곳은 서버와 같은 rvLegalMoves 로 열거하므로 불법 수를 둘 수 없다.
type rvBrain struct {
	rng *rand.Rand
}

func newRVBrain(rng *rand.Rand) *rvBrain {
	return &rvBrain{rng: rng}
}

func (b *rvBrain) decide(msg RVMessage) *RVMessage {
	if msg.Type != RVMsgGameState {
		return nil
	}
	state, ok := botPayloadAs[rvBotState](msg.Payload)
	if !ok {
		return nil
	}
	if state.YourColor == "" || state.CurrentColor != state.YourColor {
		return nil
	}
	board, ok := rvBoardFromRows(state.Board)
	if !ok {
		return nil
	}

	cell, ok := b.pick(&board, rvStone(RVColor(state.YourColor)))
	if !ok {
		// 둘 곳 없음 — 서버가 패스를 처리하므로 올 일이 없다
		return nil
	}
	return &RVMessage{Type: RVMsgMove, Payload: RVMovePayload{Row: cell.Row, Col: cell.Col}}
}

// rvBoardFromRows 스냅샷의 2차원 슬라이스를 고정 크기 판으로 옮긴다
func rvBoardFromRows(rows [][]int) (RVBoard, bool) {
	var board RVBoard
	if len(rows) != RVBoardSize {
		return board, false
	}
	for r := 0; r < RVBoardSize; r++ {
		if len(rows[r]) != RVBoardSize {
			return board, false
		}
		copy(board[r][:], rows[r])
	}
	return board, true
}

// pick stone 이 둘 칸을 고른다. 둘 곳이 없으면 false.
func (b *rvBrain) pick(board *RVBoard, stone int) (RVCell, bool) {
	moves := rvLegalMoves(board, stone)
	if len(moves) == 0 {
		return RVCell{}, false
	}
	if len(moves) == 1 {
		return moves[0], true
	}
	opp := 3 - stone

	// 종반: 끝까지 읽어 최종 돌 수 차이가 가장 큰 수
	if rvEmptyCount(board) <= rvBotSolveEmpties {
		best := moves[0]
		bestScore := -rvInf
		for _, m := range moves {
			next := rvApply(*board, m.Row, m.Col, stone, rvFlips(board, m.Row, m.Col, stone))
			score := -rvSolve(&next, opp, -rvInf, -bestScore, false)
			if score > bestScore {
				bestScore, best = score, m
			}
		}
		return best, true
	}

	// 중반: 2수 앞 형세 + 작은 무작위 폭
	best := moves[0]
	bestScore := -rvInf
	for _, m := range moves {
		next := rvApply(*board, m.Row, m.Col, stone, rvFlips(board, m.Row, m.Col, stone))
		score := -rvSearch(&next, opp, rvBotDepth-1, -rvInf, rvInf, false)
		score += b.rng.Intn(rvBotJitter)
		if score > bestScore {
			bestScore, best = score, m
		}
	}
	return best, true
}

// rvEmptyCount 빈칸 수
func rvEmptyCount(board *RVBoard) int {
	black, white := rvCount(board)
	return RVBoardSize*RVBoardSize - black - white
}

// rvDiscDiff stone 기준 돌 수 차이
func rvDiscDiff(board *RVBoard, stone int) int {
	black, white := rvCount(board)
	if stone == 1 {
		return black - white
	}
	return white - black
}

// rvSearch 깊이 제한 negamax (alpha-beta). stone 이 둘 차례인 판의 stone 기준 점수.
// 둘 곳이 없으면 패스하고 (깊이는 쓰지 않는다), 양쪽 다 없으면 끝난 판으로 채점한다.
func rvSearch(board *RVBoard, stone, depth, alpha, beta int, passed bool) int {
	if depth <= 0 {
		return rvEval(board, stone)
	}
	moves := rvLegalMoves(board, stone)
	if len(moves) == 0 {
		if passed {
			return rvDiscDiff(board, stone) * rvTerminalWeight
		}
		return -rvSearch(board, 3-stone, depth, -beta, -alpha, true)
	}
	best := -rvInf
	for _, m := range moves {
		next := rvApply(*board, m.Row, m.Col, stone, rvFlips(board, m.Row, m.Col, stone))
		score := -rvSearch(&next, 3-stone, depth-1, -beta, -alpha, false)
		if score > best {
			best = score
		}
		if best > alpha {
			alpha = best
		}
		if alpha >= beta {
			break
		}
	}
	return best
}

// rvSolve 끝까지 읽는 negamax. stone 기준 최종 돌 수 차이.
func rvSolve(board *RVBoard, stone, alpha, beta int, passed bool) int {
	moves := rvLegalMoves(board, stone)
	if len(moves) == 0 {
		if passed {
			return rvDiscDiff(board, stone)
		}
		return -rvSolve(board, 3-stone, -beta, -alpha, true)
	}
	best := -rvInf
	for _, m := range moves {
		next := rvApply(*board, m.Row, m.Col, stone, rvFlips(board, m.Row, m.Col, stone))
		score := -rvSolve(&next, 3-stone, -beta, -alpha, false)
		if score > best {
			best = score
		}
		if best > alpha {
			alpha = best
		}
		if alpha >= beta {
			break
		}
	}
	return best
}

// rvEval stone 이 둘 차례인 판의 형세 점수 (stone 기준).
// 위치 가치 + 둘 곳 수 차이(상대 둘 곳 줄이기) + 종반으로 갈수록 커지는 돌 수 차이.
func rvEval(board *RVBoard, stone int) int {
	opp := 3 - stone
	myMoves := len(rvLegalMoves(board, stone))
	oppMoves := len(rvLegalMoves(board, opp))
	if myMoves == 0 && oppMoves == 0 {
		return rvDiscDiff(board, stone) * rvTerminalWeight
	}

	score := rvPositionScore(board, stone) - rvPositionScore(board, opp)
	score += (myMoves - oppMoves) * rvMobilityWeight

	// 뒤집은 돌 수는 초반에는 오히려 짐이 되므로 빈칸이 줄수록 비중을 키운다
	if empties := rvEmptyCount(board); empties <= 20 {
		score += rvDiscDiff(board, stone) * (21 - empties) / 4
	}
	return score
}

// rvPositionScore stone 이 차지한 칸들의 위치 가치 합
func rvPositionScore(board *RVBoard, stone int) int {
	total := 0
	for r := 0; r < RVBoardSize; r++ {
		for c := 0; c < RVBoardSize; c++ {
			if board[r][c] == stone {
				total += rvCellWeight[r][c]
			}
		}
	}
	// 귀가 차 있으면 그 옆 칸의 감점을 거둔다 (변 칸 정도의 가치로 본다)
	for _, cn := range rvCornerNeighbors {
		if board[cn.corner.Row][cn.corner.Col] == 0 {
			continue
		}
		for _, n := range cn.near {
			if board[n.Row][n.Col] == stone {
				total += 5 - rvCellWeight[n.Row][n.Col]
			}
		}
	}
	return total
}

// spawnBot 방의 남은 자리에 연습봇을 앉힌다 (허브 고루틴에서 호출)
func (h *RVHub) spawnBot(room *rvRoom) {
	bot := &RVClient{wsClient: newBotWSClient(), Hub: h}
	color, err := room.Game.AddPlayer(bot.Name)
	if err != nil {
		return
	}
	bot.GameID = room.Game.ID
	bot.Color = color
	room.Clients[color] = bot
	h.sessions[bot.SessionID] = bot

	h.broadcastJoined(room, color, bot.Name)

	brain := newRVBrain(rand.New(rand.NewSource(time.Now().UnixNano())))
	go runBot(bot.Send,
		brain.decide,
		func(m RVMessage) { h.gameMessage <- RVGameMessage{Client: bot, Message: m} },
		func(m RVMessage) bool { return m.Type == RVMsgGameOver || m.Type == RVMsgSessionExpired })
}

// rvRoomHasBot 방에 연습봇이 있는지 (ntfy 억제·전적 기록 판단용)
func rvRoomHasBot(room *rvRoom) bool {
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			return true
		}
	}
	return false
}
