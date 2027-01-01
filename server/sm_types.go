package server

import (
	"time"
)

// ==================== 사목 타입 ====================

// SMColor 돌 색. 빨강이 선공이다.
type SMColor string

const (
	SMRed    SMColor = "red"
	SMYellow SMColor = "yellow"
)

// smOther 상대 색
func smOther(color SMColor) SMColor {
	if color == SMRed {
		return SMYellow
	}
	return SMRed
}

const (
	SMRows     = 6               // 세로 6칸 (row 0 이 맨 위, row 5 가 바닥)
	SMCols     = 7               // 가로 7줄
	SMConnect  = 4               // 이어야 하는 돌 수
	SMMaxMoves = SMRows * SMCols // 42칸이 다 차면 무승부
)

// SMPhase 게임 진행 단계 (내부용, 와이어에는 싣지 않는다)
type SMPhase string

const (
	SMPhaseLobby    SMPhase = "lobby"
	SMPhasePlay     SMPhase = "play"
	SMPhaseGameOver SMPhase = "game_over"
)

// SMMessageType 사목 메시지 타입
type SMMessageType string

const (
	// 클라이언트 → 서버
	SMMsgJoinGame   SMMessageType = "sm_join_game"
	SMMsgRejoinGame SMMessageType = "sm_rejoin_game"
	SMMsgMove       SMMessageType = "sm_move"
	SMMsgRematch    SMMessageType = "sm_rematch"

	// 서버 → 클라이언트
	SMMsgPlayerJoined         SMMessageType = "sm_player_joined"
	SMMsgWaitingPlayer        SMMessageType = "sm_waiting_player"
	SMMsgGameState            SMMessageType = "sm_game_state"
	SMMsgEvent                SMMessageType = "sm_event"
	SMMsgGameOver             SMMessageType = "sm_game_over"
	SMMsgRematchOffer         SMMessageType = "sm_rematch_offer"
	SMMsgRematchStatus        SMMessageType = "sm_rematch_status"
	SMMsgOpponentDisconnected SMMessageType = "sm_opponent_disconnected"
	SMMsgOpponentReconnected  SMMessageType = "sm_opponent_reconnected"
	SMMsgSessionExpired       SMMessageType = "sm_session_expired"
	SMMsgError                SMMessageType = "sm_error"
)

// SMCell 판의 칸 좌표
type SMCell struct {
	Row int `json:"row"`
	Col int `json:"col"`
}

// SMBoard Board[row][col]: 0 빈칸, 1 빨강, 2 노랑
type SMBoard [SMRows][SMCols]int

// SMGame 사목 게임 상태 (순수, 허브 비의존)
type SMGame struct {
	ID    string
	Names map[SMColor]string
	Phase SMPhase

	Board     SMBoard
	MoveCount int
	LastMove  *SMCell

	CurrentColor SMColor
	Winner       SMColor  // "" 는 무승부(또는 미정)
	EndReason    string   // "four" | "draw" | "forfeit"
	WinLine      []SMCell // 이어진 돌(4개 이상) 좌표. 무승부는 빈 슬라이스.

	Ready     bool
	StartedAt time.Time
}

// SMClient 사목 클라이언트 연결
type SMClient struct {
	wsClient
	Hub   *SMHub
	Color SMColor
}

// SMMessage 메시지 봉투
type SMMessage struct {
	Type    SMMessageType `json:"type"`
	Payload interface{}   `json:"payload,omitempty"`
}

// ==================== 클라이언트 → 서버 payload ====================

type SMJoinGamePayload struct {
	PlayerName string `json:"playerName"`
	// VsBot true 면 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 빨강)
	VsBot bool `json:"vsBot,omitempty"`
	// Room 방 코드. 생략 = 공용 매칭, "NEW" = 새 사설 방, 그 외 = 해당 코드의 방
	Room string `json:"room,omitempty"`
}

type SMRejoinGamePayload struct {
	SessionID string `json:"sessionId"`
}

// SMMovePayload 돌을 떨어뜨릴 줄 (0~6)
type SMMovePayload struct {
	Col int `json:"col"`
}

// ==================== 서버 → 클라이언트 payload ====================

// SMGameStatePayload 게임 스냅샷. 은닉 정보가 없어 YourColor 외에는 양측 동일하다.
type SMGameStatePayload struct {
	GameID       string  `json:"gameId"`
	Phase        SMPhase `json:"phase"`
	YourColor    SMColor `json:"yourColor"`
	CurrentColor SMColor `json:"currentColor"`
	RedName      string  `json:"redName"`
	YellowName   string  `json:"yellowName"`

	// 항상 6×7 로 채워 보낸다 (nil 슬라이스 금지)
	Board [][]int `json:"board"`
	// 둘 수 있는 줄 (오름차순). 진행 중이 아니면 빈 배열, nil 금지.
	LegalCols []int   `json:"legalCols"`
	LastMove  *SMCell `json:"lastMove"` // 첫 수 전에는 null
	MoveCount int     `json:"moveCount"`

	OpponentConnected bool `json:"opponentConnected"`
}

// SMEventPayload 연출용 이벤트
type SMEventPayload struct {
	Kind    string  `json:"kind"`           // "joined" | "placed" | "game_over"
	Seat    SMColor `json:"seat,omitempty"` // 행동한 돌 색 (무승부 종료는 생략)
	Name    string  `json:"name"`
	Message string  `json:"message"`
}

// SMGameOverPayload 게임 종료
type SMGameOverPayload struct {
	Winner     SMColor  `json:"winner"` // "" 는 무승부
	WinnerName string   `json:"winnerName"`
	Reason     string   `json:"reason"` // "four" | "draw" | "forfeit"
	Line       []SMCell `json:"line"`   // 이어진 돌 좌표 (무승부·몰수는 [])
}
