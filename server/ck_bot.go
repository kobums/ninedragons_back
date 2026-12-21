package server

import (
	"math/rand"
	"time"
)

// ==================== 체커 연습봇 ====================

// ckBotState 봇이 쓰는 최소 스냅샷
type ckBotState struct {
	YourColor    string  `json:"yourColor"`
	CurrentColor string  `json:"currentColor"`
	Board        [][]int `json:"board"`
	QuietMoves   int     `json:"quietMoves"`
}

// 탐색 설정. 깊이를 1부터 늘려 가며 찾고, 노드 예산을 넘으면 마지막으로 끝낸 깊이의
// 수를 쓴다. 예산이 시간 상한 구실을 해 한 수가 수십 밀리초를 넘지 않는다.
const (
	ckBotMaxDepth   = 6
	ckBotNodeBudget = 60_000
	ckBotWinScore   = 1_000_000
	ckBotInf        = 1 << 30

	// 판 위의 말이 ckBotVaryAbove 개보다 많을 때는 최고점과의 차이가
	// ckBotVaryMargin 미만인 수들 가운데 하나를 무작위로 고른다 (말 하나가 100점).
	ckBotVaryMargin = 8
	ckBotVaryAbove  = 8
)

// ckBrain 내 차례마다 서버의 합법 수 열거 함수(ckGenerate)로 수를 펼쳐
// 알파베타 탐색으로 고른다. 후보가 열거 함수에서만 나오므로 불법 수를 둘 수 없다.
type ckBrain struct {
	rng *rand.Rand
}

func newCKBrain(rng *rand.Rand) *ckBrain {
	return &ckBrain{rng: rng}
}

func (b *ckBrain) decide(msg CKMessage) *CKMessage {
	if msg.Type != CKMsgGameState {
		return nil
	}
	state, ok := botPayloadAs[ckBotState](msg.Payload)
	if !ok {
		return nil
	}
	if state.YourColor == "" || state.CurrentColor != state.YourColor {
		return nil
	}
	board, ok := ckBoardFromRows(state.Board)
	if !ok {
		return nil
	}

	move, ok := ckChooseMove(&board, CKColor(state.YourColor), state.QuietMoves, b.rng)
	if !ok {
		return nil
	}
	return &CKMessage{Type: CKMsgMove, Payload: CKMovePayload{From: move.From, Path: move.Path}}
}

// ckBoardFromRows 스냅샷의 2차원 배열을 판으로 옮긴다. 8×8 이 아니거나 모르는 값이 있으면 false.
func ckBoardFromRows(rows [][]int) (ckBoard, bool) {
	var board ckBoard
	if len(rows) != CKBoardSize {
		return board, false
	}
	for r := 0; r < CKBoardSize; r++ {
		if len(rows[r]) != CKBoardSize {
			return board, false
		}
		for c := 0; c < CKBoardSize; c++ {
			v := rows[r][c]
			if v < CKEmpty || v > CKWhiteKing {
				return board, false
			}
			board[r][c] = v
		}
	}
	return board, true
}

// ckSearch 탐색 한 번의 노드 장부
type ckSearch struct {
	nodes   int
	budget  int
	aborted bool
}

// ckChooseMove color 차례의 판에서 둘 수를 고른다. 둘 수가 없으면 false.
func ckChooseMove(b *ckBoard, color CKColor, quiet int, rng *rand.Rand) (CKMove, bool) {
	move, _, ok := ckSearchMove(b, color, quiet, rng)
	return move, ok
}

// ckSearchMove ckChooseMove 의 본체. 끝까지 읽은 깊이도 함께 돌려준다 (수가 하나뿐이면 0).
//
// 뿌리 수를 섞어 두고 "더 좋을 때만" 바꾸므로 같은 점수의 수는 무작위로 갈린다.
// 여기에 더해 말이 많은 초·중반에는 최고점에서 ckBotVaryMargin 안쪽인 수들 가운데
// 하나를 무작위로 고른다. 그러지 않으면 봇이 매번 같은 수순만 둔다.
// 끝내기와 승패가 읽힌 자리에서는 최고점 수만 둔다.
func ckSearchMove(b *ckBoard, color CKColor, quiet int, rng *rand.Rand) (CKMove, int, bool) {
	var buf [ckGenBuf]ckSeq
	moves := ckGenerate(b, color, buf[:0])
	if len(moves) == 0 {
		return CKMove{}, 0, false
	}
	if len(moves) == 1 {
		return moves[0].move(), 0, true
	}
	rng.Shuffle(len(moves), func(i, j int) { moves[i], moves[j] = moves[j], moves[i] })

	margin := 0
	if black, white := ckCount(b); black+white > ckBotVaryAbove {
		margin = ckBotVaryMargin
	}

	search := &ckSearch{budget: ckBotNodeBudget}
	scores := make([]int, len(moves))
	chosen := moves[0]
	reached := 0
	for depth := 1; depth <= ckBotMaxDepth; depth++ {
		best := -ckBotInf
		bestIdx := 0
		for i := range moves {
			// floor 보다 큰 점수는 정확한 값으로, 그 이하는 "floor 이하" 로만 돌아온다
			floor := -ckBotInf
			if best > -ckBotInf {
				floor = best - margin
			}
			next := *b
			nextQuiet := ckQuietAfter(b, &moves[i], quiet)
			ckApply(&next, &moves[i])
			score := -search.negamax(&next, ckOther(color), depth-1, 1, nextQuiet, -ckBotInf, -floor)
			if search.aborted {
				break
			}
			scores[i] = score
			if score > best {
				best = score
				bestIdx = i
			}
		}
		if search.aborted {
			break
		}

		decided := best >= ckBotWinScore-1000 || best <= -ckBotWinScore+1000
		pick := bestIdx
		if margin > 0 && !decided {
			count := 0
			for i := range moves {
				if scores[i] > best-margin {
					count++
					if rng.Intn(count) == 0 {
						pick = i
					}
				}
			}
		}
		chosen = moves[pick]
		reached = depth

		// 다음 깊이에서는 이번 최고점 수부터 본다 (가지치기가 잘 듣는다)
		top := moves[bestIdx]
		copy(moves[1:bestIdx+1], moves[:bestIdx])
		moves[0] = top
		// 승패가 확정된 줄기를 찾았으면 더 깊이 볼 필요가 없다
		if decided {
			break
		}
	}
	return chosen.move(), reached, true
}

// ckQuietAfter 수 m 을 둔 뒤의 "조용한 수" 계수. 잡기나 말(킹 아닌 말)의 이동이면 0.
func ckQuietAfter(b *ckBoard, m *ckSeq, quiet int) int {
	if m.jump || !ckIsKing(b[m.from.r][m.from.c]) {
		return 0
	}
	return quiet + 1
}

// negamax color 차례 기준 점수. 잡기가 걸린 자리는 깊이가 다해도 끝까지 읽는다.
func (s *ckSearch) negamax(b *ckBoard, color CKColor, depth, ply, quiet, alpha, beta int) int {
	s.nodes++
	if s.nodes > s.budget {
		s.aborted = true
		return 0
	}

	var buf [ckGenBuf]ckSeq
	moves := ckGenerate(b, color, buf[:0])
	if len(moves) == 0 {
		// 말이 없거나 둘 수 없음 → 패배. 빨리 지는 쪽을 더 나쁘게 본다.
		return -ckBotWinScore + ply
	}
	if quiet >= CKDrawAt {
		return 0
	}
	if depth <= 0 && !moves[0].jump {
		return ckEvaluate(b, color)
	}

	best := -ckBotInf
	// next 는 반복문 밖에 둔다 (안에서 선언하면 재귀 호출 때문에 힙으로 밀려난다)
	var next ckBoard
	for i := range moves {
		next = *b
		nextQuiet := ckQuietAfter(b, &moves[i], quiet)
		ckApply(&next, &moves[i])
		score := -s.negamax(&next, ckOther(color), depth-1, ply+1, nextQuiet, -beta, -alpha)
		if s.aborted {
			return 0
		}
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

// 평가 가중치
const (
	ckValMan      = 100
	ckValKing     = 170
	ckValBackRow  = 8  // 뒷줄을 지키는 말 (상대에게 말이 남아 있을 때만)
	ckValCenter   = 2  // 가운데 네 열의 말
	ckValKingMid  = 8  // 가운데 16칸의 킹
	ckValKingEdge = -6 // 가장자리의 킹
	ckValTrade    = 150
	ckValChase    = 4
)

// ckAdvance 전진한 줄 수(0~6)에 따른 말 가산점. 승격이 가까울수록 크다.
var ckAdvance = [CKBoardSize]int{0, 2, 4, 7, 11, 16, 22, 0}

// ckEvaluate color 관점의 판 평가.
// 말 수와 킹 가중, 전진, 뒷줄 지키기, 가운데 장악에 더해
// 앞선 쪽은 맞바꿀수록, 그리고 끝내기에서 상대 말에 다가갈수록 점수를 받는다
// (킹끼리 맴돌다 80수 무승부로 흐르지 않게 한다).
func ckEvaluate(b *ckBoard, color CKColor) int {
	score := 0 // 흑 기준
	var bMen, wMen, bKings, wKings, bBack, wBack int
	var bPos, wPos [12]CKCell
	bN, wN := 0, 0

	for r := 0; r < CKBoardSize; r++ {
		for c := 0; c < CKBoardSize; c++ {
			piece := b[r][c]
			if piece == CKEmpty {
				continue
			}
			mid := c >= 2 && c <= 5
			switch piece {
			case CKBlackMan:
				bMen++
				score += ckAdvance[CKBoardSize-1-r]
				if r == CKBoardSize-1 {
					bBack++
				}
				if mid {
					score += ckValCenter
				}
			case CKWhiteMan:
				wMen++
				score -= ckAdvance[r]
				if r == 0 {
					wBack++
				}
				if mid {
					score -= ckValCenter
				}
			case CKBlackKing:
				bKings++
				score += ckKingPlace(r, c)
			case CKWhiteKing:
				wKings++
				score -= ckKingPlace(r, c)
			}
			if ckPieceColor(piece) == CKBlack {
				if bN < len(bPos) {
					bPos[bN] = CKCell{Row: r, Col: c}
					bN++
				}
			} else if wN < len(wPos) {
				wPos[wN] = CKCell{Row: r, Col: c}
				wN++
			}
		}
	}

	bMat := bMen*ckValMan + bKings*ckValKing
	wMat := wMen*ckValMan + wKings*ckValKing
	score += bMat - wMat

	if wMen > 0 {
		score += bBack * ckValBackRow
	}
	if bMen > 0 {
		score -= wBack * ckValBackRow
	}

	// 앞선 쪽은 말을 맞바꿀수록 유리하다
	if bMat+wMat > 0 {
		score += (bMat - wMat) * ckValTrade / (bMat + wMat)
	}

	// 끝내기: 앞선 쪽 킹이 상대 말에 다가가도록 민다
	if bN+wN <= 8 && bMat != wMat {
		if bMat > wMat {
			score += ckChase(b, bPos[:bN], wPos[:wN])
		} else {
			score -= ckChase(b, wPos[:wN], bPos[:bN])
		}
	}

	if color == CKBlack {
		return score
	}
	return -score
}

// ckKingPlace 킹의 자리 점수: 가운데는 가산, 가장자리는 감점
func ckKingPlace(r, c int) int {
	if r >= 2 && r <= 5 && c >= 2 && c <= 5 {
		return ckValKingMid
	}
	if r == 0 || r == CKBoardSize-1 || c == 0 || c == CKBoardSize-1 {
		return ckValKingEdge
	}
	return 0
}

// ckChase 앞선 쪽(strong)의 킹마다 가장 가까운 상대 말까지의 거리를 재서
// 가까울수록 큰 점수를 준다
func ckChase(b *ckBoard, strong, weak []CKCell) int {
	total := 0
	for _, s := range strong {
		if !ckIsKing(b[s.Row][s.Col]) {
			continue
		}
		nearest := CKBoardSize
		for _, w := range weak {
			dr, dc := s.Row-w.Row, s.Col-w.Col
			if dr < 0 {
				dr = -dr
			}
			if dc < 0 {
				dc = -dc
			}
			if dc > dr {
				dr = dc
			}
			if dr < nearest {
				nearest = dr
			}
		}
		total += (CKBoardSize - nearest) * ckValChase
	}
	return total
}

// spawnBot 방의 남은 자리에 연습봇을 앉힌다 (허브 고루틴에서 호출)
func (h *CKHub) spawnBot(room *ckRoom) {
	bot := &CKClient{wsClient: newBotWSClient(), Hub: h}
	color, err := room.Game.AddPlayer(bot.Name)
	if err != nil {
		return
	}
	bot.GameID = room.Game.ID
	bot.Color = color
	room.Clients[color] = bot
	h.sessions[bot.SessionID] = bot

	h.broadcastJoined(room, color, bot.Name)

	brain := newCKBrain(rand.New(rand.NewSource(time.Now().UnixNano())))
	go runBot(bot.Send,
		brain.decide,
		func(m CKMessage) { h.gameMessage <- CKGameMessage{Client: bot, Message: m} },
		func(m CKMessage) bool { return m.Type == CKMsgGameOver || m.Type == CKMsgSessionExpired })
}

// ckRoomHasBot 방에 연습봇이 있는지 (ntfy 억제·전적 기록 판단용)
func ckRoomHasBot(room *ckRoom) bool {
	for _, c := range room.Clients {
		if c != nil && c.Bot {
			return true
		}
	}
	return false
}
