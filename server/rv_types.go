package server

import (
	"time"
)

// ==================== 리버시 타입 ====================

// RVColor 돌 색. 흑이 선공이다.
type RVColor string

const (
	RVBlack RVColor = "black"
	RVWhite RVColor = "white"
)

// rvOther 상대 색
func rvOther(color RVColor) RVColor {
	if color == RVBlack {
		return RVWhite
	}
	return RVBlack
}

const (
	RVBoardSize = 8 // 8×8 칸
)

// RVBoard 판. [row][col], row 0 이 위, col 0 이 왼쪽. 0 빈칸, 1 흑, 2 백.
type RVBoard [RVBoardSize][RVBoardSize]int

// RVPhase 게임 진행 단계 (내부용 — 와이어에는 싣지 않는다)
type RVPhase string

const (
	RVPhaseLobby    RVPhase = "lobby"
	RVPhasePlay     RVPhase = "play"
	RVPhaseGameOver RVPhase = "game_over"
)

// RVMessageType 리버시 메시지 타입
type RVMessageType string

const (
	// 클라이언트 → 서버
	RVMsgJoinGame   RVMessageType = "rv_join_game"
	RVMsgRejoinGame RVMessageType = "rv_rejoin_game"
	RVMsgMove       RVMessageType = "rv_move"
	RVMsgRematch    RVMessageType = "rv_rematch"

	// 서버 → 클라이언트
	RVMsgPlayerJoined         RVMessageType = "rv_player_joined"
	RVMsgWaitingPlayer        RVMessageType = "rv_waiting_player"
	RVMsgGameState            RVMessageType = "rv_game_state"
	RVMsgEvent                RVMessageType = "rv_event"
	RVMsgGameOver             RVMessageType = "rv_game_over"
	RVMsgRematchOffer         RVMessageType = "rv_rematch_offer"
	RVMsgRematchStatus        RVMessageType = "rv_rematch_status"
	RVMsgOpponentDisconnected RVMessageType = "rv_opponent_disconnected"
	RVMsgOpponentReconnected  RVMessageType = "rv_opponent_reconnected"
	RVMsgSessionExpired       RVMessageType = "rv_session_expired"
	RVMsgError                RVMessageType = "rv_error"
)

// RVCell 판 위의 칸 좌표
type RVCell struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// RVGame 리버시 게임 상태 (순수, 허브 비의존)
type RVGame struct {
	ID    string
	Names map[RVColor]string
	Phase RVPhase

	Board       RVBoard
	MoveCount   int      // 놓인 수 (패스 제외)
	LastMove    *RVCell  // 직전에 놓인 칸. 첫 수 전에는 nil.
	LastFlipped []RVCell // 직전 수로 뒤집힌 칸. 항상 빈 슬라이스 이상.

	// LastPassed 직전 수 뒤에 둘 곳이 없어 자동으로 차례를 넘긴 색. 없으면 "".
	// 허브가 passed 이벤트를 낼 때 읽는다. 다음 수에서 지워진다.
	LastPassed RVColor

	CurrentColor RVColor
	Winner       RVColor // "" 는 무승부(또는 미정)
	EndReason    string  // "count" | "draw" | "forfeit"

	Ready     bool
	StartedAt time.Time
}

// RVClient 리버시 클라이언트 연결
type RVClient struct {
	wsClient
	Hub   *RVHub
	Color RVColor
}

// RVMessage 메시지 봉투
type RVMessage struct {
	Type    RVMessageType `json:"type"`
	Payload interface{}   `json:"payload,omitempty"`
}

// ==================== 클라이언트 → 서버 payload ====================

type RVJoinGamePayload struct {
	PlayerName string `json:"playerName"`
	// VsBot true 면 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 흑)
	VsBot bool `json:"vsBot,omitempty"`
	// Room 방 코드. 생략 = 공용 매칭, "NEW" = 새 사설 방, 그 외 = 해당 코드의 방
	Room string `json:"room,omitempty"`
}

type RVRejoinGamePayload struct {
	SessionID string `json:"sessionId"`
}

// RVMovePayload 돌을 놓을 칸
type RVMovePayload struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// ==================== 서버 → 클라이언트 payload ====================

// RVGameStatePayload 게임 스냅샷. 은닉 정보가 없어 YourColor 와
// OpponentConnected 외에는 양측 동일하다.
type RVGameStatePayload struct {
	GameID       string  `json:"gameId"`
	Phase        RVPhase `json:"phase"`
	YourColor    RVColor `json:"yourColor"`
	CurrentColor RVColor `json:"currentColor"` // 종료 후에는 ""
	BlackName    string  `json:"blackName"`
	WhiteName    string  `json:"whiteName"`

	// 항상 8×8 로 채워 보낸다 (nil 슬라이스 금지)
	Board      [][]int `json:"board"`
	BlackCount int     `json:"blackCount"`
	WhiteCount int     `json:"whiteCount"`

	// CurrentColor 가 둘 수 있는 칸. 양쪽에 같은 값을 보낸다. 항상 배열.
	LegalMoves  []RVCell `json:"legalMoves"`
	LastMove    *RVCell  `json:"lastMove"`    // 첫 수 전에는 null
	LastFlipped []RVCell `json:"lastFlipped"` // 항상 배열
	MoveCount   int      `json:"moveCount"`

	OpponentConnected bool `json:"opponentConnected"`
}

// RVEventPayload 연출용 이벤트
type RVEventPayload struct {
	Kind    string  `json:"kind"`           // "joined" | "placed" | "passed" | "game_over"
	Seat    RVColor `json:"seat,omitempty"` // 행동한 돌 색 (무승부 종료는 생략)
	Name    string  `json:"name"`
	Message string  `json:"message"`
}

// RVGameOverPayload 게임 종료
type RVGameOverPayload struct {
	Winner     RVColor `json:"winner"` // "" 는 무승부
	WinnerName string  `json:"winnerName"`
	Reason     string  `json:"reason"` // "count" | "draw" | "forfeit"
	BlackCount int     `json:"blackCount"`
	WhiteCount int     `json:"whiteCount"`
}
