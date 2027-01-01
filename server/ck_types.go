package server

import (
	"time"
)

// ==================== 체커 타입 ====================

// CKColor 말 색. 흑이 선공이다.
type CKColor string

const (
	CKBlack CKColor = "black"
	CKWhite CKColor = "white"
)

// ckOther 상대 색
func ckOther(color CKColor) CKColor {
	if color == CKBlack {
		return CKWhite
	}
	return CKBlack
}

const (
	CKBoardSize = 8  // 8×8 판. 말은 (row+col) 이 홀수인 어두운 칸에만 놓인다
	CKDrawAt    = 80 // 잡기도 말(킹 아닌 말)의 이동도 없이 지나면 무승부가 되는 수 (양쪽 합)
)

// 칸 값
const (
	CKEmpty     = 0
	CKBlackMan  = 1
	CKWhiteMan  = 2
	CKBlackKing = 3
	CKWhiteKing = 4
)

// ckBoard 판. [row][col], row 0 이 위, col 0 이 왼쪽.
type ckBoard = [CKBoardSize][CKBoardSize]int

// CKPhase 게임 진행 단계 (내부용 — 와이어에는 싣지 않는다)
type CKPhase string

const (
	CKPhaseLobby    CKPhase = "lobby"
	CKPhasePlay     CKPhase = "play"
	CKPhaseGameOver CKPhase = "game_over"
)

// CKMessageType 체커 메시지 타입
type CKMessageType string

const (
	// 클라이언트 → 서버
	CKMsgJoinGame   CKMessageType = "ck_join_game"
	CKMsgRejoinGame CKMessageType = "ck_rejoin_game"
	CKMsgMove       CKMessageType = "ck_move"
	CKMsgRematch    CKMessageType = "ck_rematch"

	// 서버 → 클라이언트
	CKMsgPlayerJoined         CKMessageType = "ck_player_joined"
	CKMsgWaitingPlayer        CKMessageType = "ck_waiting_player"
	CKMsgGameState            CKMessageType = "ck_game_state"
	CKMsgEvent                CKMessageType = "ck_event"
	CKMsgGameOver             CKMessageType = "ck_game_over"
	CKMsgRematchOffer         CKMessageType = "ck_rematch_offer"
	CKMsgRematchStatus        CKMessageType = "ck_rematch_status"
	CKMsgOpponentDisconnected CKMessageType = "ck_opponent_disconnected"
	CKMsgOpponentReconnected  CKMessageType = "ck_opponent_reconnected"
	CKMsgSessionExpired       CKMessageType = "ck_session_expired"
	CKMsgError                CKMessageType = "ck_error"
)

// CKCell 판의 칸 좌표 (회전하지 않은 절대 좌표)
type CKCell struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// CKMove 완전한 수 하나. 일반 이동은 Path 길이 1·Captures 빈 배열,
// 연속 잡기는 Path 에 착지 칸이 순서대로, Captures 에 잡히는 칸이 같은 순서로 들어간다.
// Path·Captures 는 항상 배열이다 (nil 금지).
type CKMove struct {
	From     CKCell   `json:"from"`
	Path     []CKCell `json:"path"`
	Captures []CKCell `json:"captures"`
}

// CKMoveResult 둔 수의 결과 (이벤트 문구용)
type CKMoveResult struct {
	Move     CKMove
	Captured int  // 잡은 말 수
	Crowned  bool // 이 수로 킹이 됐는지
}

// CKGame 체커 게임 상태 (순수, 허브 비의존)
type CKGame struct {
	ID    string
	Names map[CKColor]string
	Phase CKPhase

	// Board[row][col]: 0 빈칸, 1 흑 말, 2 백 말, 3 흑 킹, 4 백 킹
	Board      ckBoard
	MoveCount  int     // 지금까지 둔 수 (양쪽 합)
	QuietMoves int     // 잡기·말 이동 없이 지난 수
	LastMove   *CKMove // 직전 수

	CurrentColor CKColor
	Winner       CKColor // "" 는 무승부(또는 미정)
	EndReason    string  // "capture_all" | "no_moves" | "draw" | "forfeit"

	Ready     bool
	StartedAt time.Time
}

// CKClient 체커 클라이언트 연결
type CKClient struct {
	wsClient
	Hub   *CKHub
	Color CKColor
}

// CKMessage 메시지 봉투
type CKMessage struct {
	Type    CKMessageType `json:"type"`
	Payload interface{}   `json:"payload,omitempty"`
}

// ==================== 클라이언트 → 서버 payload ====================

type CKJoinGamePayload struct {
	PlayerName string `json:"playerName"`
	// VsBot true 면 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 흑)
	VsBot bool `json:"vsBot,omitempty"`
	// Room 방 코드. 생략 = 공용 매칭, "NEW" = 새 사설 방, 그 외 = 해당 코드의 방
	Room string `json:"room,omitempty"`
}

type CKRejoinGamePayload struct {
	SessionID string `json:"sessionId"`
}

// CKMovePayload 수 하나. Path 는 착지 칸을 순서대로 적는다.
// 스냅샷 legalMoves 중 하나와 From·Path 가 정확히 같아야 한다.
type CKMovePayload struct {
	From CKCell   `json:"from"`
	Path []CKCell `json:"path"`
}

// ==================== 서버 → 클라이언트 payload ====================

// CKGameStatePayload 게임 스냅샷. 은닉 정보가 없어 YourColor 외에는 양측 동일하다.
type CKGameStatePayload struct {
	GameID       string  `json:"gameId"`
	Phase        CKPhase `json:"phase"`
	YourColor    CKColor `json:"yourColor"`
	CurrentColor CKColor `json:"currentColor"`
	BlackName    string  `json:"blackName"`
	WhiteName    string  `json:"whiteName"`

	// 항상 8×8 로 채워 보낸다 (nil 슬라이스 금지)
	Board      [][]int `json:"board"`
	BlackCount int     `json:"blackCount"` // 남은 말 수 (킹 포함)
	WhiteCount int     `json:"whiteCount"`

	// CurrentColor 의 완전한 수 전부. 항상 배열 (종료 후에는 [])
	LegalMoves  []CKMove `json:"legalMoves"`
	MustCapture bool     `json:"mustCapture"` // 이번 차례에 잡기가 강제인지
	LastMove    *CKMove  `json:"lastMove"`    // 첫 수 전에는 null

	MoveCount  int `json:"moveCount"`
	QuietMoves int `json:"quietMoves"`
	DrawAt     int `json:"drawAt"`

	OpponentConnected bool `json:"opponentConnected"`
}

// CKEventPayload 연출용 이벤트
type CKEventPayload struct {
	Kind    string  `json:"kind"`           // "joined" | "moved" | "captured" | "crowned" | "game_over"
	Seat    CKColor `json:"seat,omitempty"` // 행동한 색 (무승부 종료는 생략)
	Name    string  `json:"name"`
	Message string  `json:"message"`
}

// CKGameOverPayload 게임 종료
type CKGameOverPayload struct {
	Winner     CKColor `json:"winner"` // "" 는 무승부
	WinnerName string  `json:"winnerName"`
	Reason     string  `json:"reason"` // "capture_all" | "no_moves" | "draw" | "forfeit"
	BlackCount int     `json:"blackCount"`
	WhiteCount int     `json:"whiteCount"`
}
