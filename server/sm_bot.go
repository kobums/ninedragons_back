package server

import (
	"math/rand"
	"time"
)

// ==================== 사목 연습봇 ====================

// smBotState 봇이 쓰는 최소 스냅샷
type smBotState struct {
	YourColor    string  `json:"yourColor"`
	CurrentColor string  `json:"currentColor"`
	Board        [][]int `json:"board"`
}

const (
	// smBotDepth 탐색 깊이 (내 수부터 센 수의 개수)
	smBotDepth = 5
	// smBotWin 승리 점수. 남은 깊이를 더해 빠른 승리·늦은 패배를 고른다.
	smBotWin = 1_000_000
	// smBotJitter 비슷한 수 사이에서 판마다 다른 수를 두게 하는 잡음 폭.
	// 평가 단위(둘 이은 창 8점)보다 작아 뚜렷한 차이는 뒤집지 않는다.
	smBotJitter = 4
)

// smColOrder 가운데 줄부터 살피는 순서 (가지치기 효율과 가운데 선호)
var smColOrder = [SMCols]int{3, 2, 4, 1, 5, 0, 6}

// smColWeight 줄별 가운데 가산점
var smColWeight = [SMCols]int{0, 1, 2, 3, 2, 1, 0}

// smWindows 넷을 이을 수 있는 모든 자리 (가로 24 + 세로 21 + 대각 24 = 69)
var smWindows = func() [][SMConnect]SMCell {
	windows := [][SMConnect]SMCell{}
	for r := 0; r < SMRows; r++ {
		for c := 0; c < SMCols; c++ {
			for _, dir := range smDirs {
				endR := r + dir[0]*(SMConnect-1)
				endC := c + dir[1]*(SMConnect-1)
				if !smInBoard(endR, endC) {
					continue
				}
				var w [SMConnect]SMCell
				for i := 0; i < SMConnect; i++ {
					w[i] = SMCell{Row: r + dir[0]*i, Col: c + dir[1]*i}
				}
				windows = append(windows, w)
			}
		}
	}
	return windows
}()

// smBrain 내 차례마다 둘 줄을 고른다. 우선순위:
// 바로 이기는 수 > 상대의 바로 이기는 수 막기 > 두면 상대가 바로 이기는 줄 피하기 >
// 얕은 탐색(가운데 선호 평가). 후보는 서버의 합법 수 열거(smLegalCols)에서만 나온다.
type smBrain struct {
	rng   *rand.Rand
	depth int
}

func newSMBrain(rng *rand.Rand) *smBrain {
	return &smBrain{rng: rng, depth: smBotDepth}
}

func (b *smBrain) decide(msg SMMessage) *SMMessage {
	if msg.Type != SMMsgGameState {
		return nil
	}
	state, ok := botPayloadAs[smBotState](msg.Payload)
	if !ok {
		return nil
	}
	if state.YourColor == "" || state.CurrentColor != state.YourColor {
		return nil
	}
	if len(state.Board) != SMRows {
		return nil
	}

	var board SMBoard
	for r := 0; r < SMRows; r++ {
		if len(state.Board[r]) != SMCols {
			return nil
		}
		copy(board[r][:], state.Board[r])
	}

	col := b.chooseCol(&board, smStone(SMColor(state.YourColor)))
	if col < 0 {
		// 둘 수 있는 줄이 없다 (이미 끝난 판)
		return nil
	}
	return &SMMessage{Type: SMMsgMove, Payload: SMMovePayload{Col: col}}
}

// chooseCol me(1 빨강, 2 노랑) 차례에 둘 줄. 둘 수 있는 줄이 없으면 -1.
// board 는 탐색 중 잠시 바뀌지만 돌아올 때는 원래대로다.
func (b *smBrain) chooseCol(board *SMBoard, me int) int {
	legal := smLegalCols(board)
	if len(legal) == 0 {
		return -1
	}
	opp := 3 - me

	// 1) 바로 이기는 수
	for _, col := range legal {
		if smWinsByDrop(board, col, me) {
			return col
		}
	}
	// 2) 상대의 바로 이기는 수 막기
	for _, col := range legal {
		if smWinsByDrop(board, col, opp) {
			return col
		}
	}

	// 3) 두면 상대가 바로 이기게 되는 줄은 뺀다 (전부 그렇다면 어쩔 수 없이 전체)
	safe := make([]int, 0, len(legal))
	for _, col := range legal {
		row := smDropRow(board, col)
		board[row][col] = me
		gives := false
		for _, reply := range smLegalCols(board) {
			if smWinsByDrop(board, reply, opp) {
				gives = true
				break
			}
		}
		board[row][col] = 0
		if !gives {
			safe = append(safe, col)
		}
	}
	candidates := safe
	if len(candidates) == 0 {
		candidates = legal
	}

	// 4) 탐색. 승패가 갈리지 않은 점수에는 작은 잡음을 더해 판마다 수가 달라지게 한다.
	bestScore := 0
	best := -1
	ties := 0
	for _, col := range candidates {
		row := smDropRow(board, col)
		board[row][col] = me
		score := -smSearch(board, opp, b.depth-1, -2*smBotWin, 2*smBotWin)
		board[row][col] = 0

		if score > -smBotWin/2 && score < smBotWin/2 {
			score += b.rng.Intn(smBotJitter)
		}
		switch {
		case best < 0 || score > bestScore:
			bestScore, best, ties = score, col, 1
		case score == bestScore:
			// 동점 무작위 선택 (reservoir sampling)
			ties++
			if b.rng.Intn(ties) == 0 {
				best = col
			}
		}
	}
	return best
}

// smSearch stone 차례의 네가맥스(알파베타). 점수는 stone 쪽에서 본 값이다.
func smSearch(board *SMBoard, stone, depth, alpha, beta int) int {
	if depth <= 0 {
		return smEvaluate(board, stone)
	}

	moved := false
	best := -2 * smBotWin
	for _, col := range smColOrder {
		row := smDropRow(board, col)
		if row < 0 {
			continue
		}
		moved = true

		board[row][col] = stone
		var score int
		if smHasFour(board, row, col) {
			score = smBotWin + depth
		} else {
			score = -smSearch(board, 3-stone, depth-1, -beta, -alpha)
		}
		board[row][col] = 0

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
	if !moved {
		// 판이 가득 참: 무승부
		return 0
	}
	return best
}

// smEvaluate stone 쪽에서 본 판 평가. 한쪽 돌만 있는 창을 돌 수에 따라 세고
// 가운데 줄에 놓인 돌에 가산점을 준다.
func smEvaluate(board *SMBoard, stone int) int {
	score := 0
	for _, w := range smWindows {
		mine, theirs := 0, 0
		for _, cell := range w {
			switch board[cell.Row][cell.Col] {
			case 0:
			case stone:
				mine++
			default:
				theirs++
			}
		}
		switch {
		case mine > 0 && theirs == 0:
			score += smWindowValue(mine)
		case theirs > 0 && mine == 0:
			score -= smWindowValue(theirs)
		}
	}
	for r := 0; r < SMRows; r++ {
		for c := 0; c < SMCols; c++ {
			switch board[r][c] {
			case 0:
			case stone:
				score += smColWeight[c]
			default:
				score -= smColWeight[c]
			}
		}
	}
	return score
}

// smWindowValue 한쪽 돌만 count 개 있는 창의 가치
func smWindowValue(count int) int {
	switch count {
	case 1:
		return 1
	case 2:
		return 8
	case 3:
		return 40
	}
	return smBotWin
}

// smWinsByDrop col 줄에 stone 을 떨어뜨리면 바로 넷이 이어지는지 (판은 그대로 둔다)
func smWinsByDrop(board *SMBoard, col, stone int) bool {
	row := smDropRow(board, col)
	if row < 0 {
		return false
	}
	board[row][col] = stone
	won := smHasFour(board, row, col)
	board[row][col] = 0
	return won
}

// smHasFour (row,col) 돌을 지나는 넷 이상의 연속이 있는지.
// smWinLine 과 같은 판정이지만 좌표를 모으지 않아 탐색에서 쓴다.
func smHasFour(board *SMBoard, row, col int) bool {
	stone := board[row][col]
	if stone == 0 {
		return false
	}
	for _, dir := range smDirs {
		length := 1
		r, c := row+dir[0], col+dir[1]
		for smInBoard(r, c) && board[r][c] == stone {
			length++
			r, c = r+dir[0], c+dir[1]
		}
		r, c = row-dir[0], col-dir[1]
		for smInBoard(r, c) && board[r][c] == stone {
			length++
			r, c = r-dir[0], c-dir[1]
		}
		if length >= SMConnect {
			return true
		}
	}
	return false
}

// spawnBot 방의 남은 자리에 연습봇을 앉힌다 (허브 고루틴에서 호출)
func (h *SMHub) spawnBot(room *smRoom) {
	bot := &SMClient{wsClient: newBotWSClient(), Hub: h}
	color, err := room.Game.AddPlayer(bot.Name)
	if err != nil {
		return
	}
	bot.GameID = room.Game.ID
	bot.Color = color
	room.Clients[color] = bot
	h.sessions[bot.SessionID] = bot

	h.broadcastJoined(room, color, bot.Name)

	brain := newSMBrain(rand.New(rand.NewSource(time.Now().UnixNano())))
	go runBot(bot.Send,
		brain.decide,
		func(m SMMessage) { h.gameMessage <- SMGameMessage{Client: bot, Message: m} },
		func(m SMMessage) bool { return m.Type == SMMsgGameOver || m.Type == SMMsgSessionExpired })
}

// smRoomHasBot 방에 연습봇이 있는지 (ntfy 억제·전적 기록 판단용)
func smRoomHasBot(room *smRoom) bool {
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			return true
		}
	}
	return false
}
