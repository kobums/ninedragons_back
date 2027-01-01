package server

import (
	"time"
)

// ==================== 숫자 야구 타입 ====================

// NBSide 자리. 먼저 입장한 쪽이 first(선공)다.
type NBSide string

const (
	NBFirst  NBSide = "first"
	NBSecond NBSide = "second"
)

// nbSides 고정 순서로 돌 때 쓴다 (map 순회는 순서가 흔들린다)
var nbSides = [2]NBSide{NBFirst, NBSecond}

// nbOther 상대 자리
func nbOther(side NBSide) NBSide {
	if side == NBFirst {
		return NBSecond
	}
	return NBFirst
}

const (
	NBDigits    = 3  // 비밀 숫자 자릿수
	NBMaxRounds = 12 // 12라운드까지 아무도 못 맞히면 무승부
)

// NBPhase 게임 진행 단계. 와이어에는 setup·play 만 싣는다.
type NBPhase string

const (
	NBPhaseLobby    NBPhase = "lobby"
	NBPhaseSetup    NBPhase = "setup" // 두 사람이 각자 비밀 숫자를 정하는 단계
	NBPhasePlay     NBPhase = "play"
	NBPhaseGameOver NBPhase = "game_over"
)

// NBMessageType 숫자 야구 메시지 타입
type NBMessageType string

const (
	// 클라이언트 → 서버
	NBMsgJoinGame   NBMessageType = "nb_join_game"
	NBMsgRejoinGame NBMessageType = "nb_rejoin_game"
	NBMsgSetSecret  NBMessageType = "nb_set_secret"
	NBMsgGuess      NBMessageType = "nb_guess"
	NBMsgRematch    NBMessageType = "nb_rematch"

	// 서버 → 클라이언트
	NBMsgPlayerJoined         NBMessageType = "nb_player_joined"
	NBMsgWaitingPlayer        NBMessageType = "nb_waiting_player"
	NBMsgGameState            NBMessageType = "nb_game_state"
	NBMsgEvent                NBMessageType = "nb_event"
	NBMsgGameOver             NBMessageType = "nb_game_over"
	NBMsgRematchOffer         NBMessageType = "nb_rematch_offer"
	NBMsgRematchStatus        NBMessageType = "nb_rematch_status"
	NBMsgOpponentDisconnected NBMessageType = "nb_opponent_disconnected"
	NBMsgOpponentReconnected  NBMessageType = "nb_opponent_reconnected"
	NBMsgSessionExpired       NBMessageType = "nb_session_expired"
	NBMsgError                NBMessageType = "nb_error"
)

// NBGuess 추리 한 번과 그 결과
type NBGuess struct {
	Guess  string `json:"guess"`
	Strike int    `json:"strike"`
	Ball   int    `json:"ball"`
}

// NBGame 숫자 야구 게임 상태 (순수, 허브 비의존)
type NBGame struct {
	ID    string
	Names map[NBSide]string
	Phase NBPhase

	// Secrets[side]: 그 자리의 비밀 숫자. 아직 안 정했으면 키가 없다.
	Secrets map[NBSide]string
	// Guesses[side]: 그 자리가 상대 숫자에 한 추리, 오래된 것부터.
	Guesses map[NBSide][]NBGuess
	// Solved[side]: 이번 판에서 3스트라이크를 했는지
	Solved map[NBSide]bool

	CurrentSide NBSide // play 단계에서 지금 추리할 쪽. 종료 후에는 "".
	Round       int    // 지금 라운드 (1부터)

	Winner    NBSide // "" 는 무승부(또는 미정)
	EndReason string // "solved" | "both_solved" | "max_rounds" | "forfeit"

	Ready     bool
	StartedAt time.Time
}

// NBClient 숫자 야구 클라이언트 연결
type NBClient struct {
	wsClient
	Hub  *NBHub
	Side NBSide
}

// NBMessage 메시지 봉투
type NBMessage struct {
	Type    NBMessageType `json:"type"`
	Payload interface{}   `json:"payload,omitempty"`
}

// ==================== 클라이언트 → 서버 payload ====================

type NBJoinGamePayload struct {
	PlayerName string `json:"playerName"`
	// VsBot true 면 대기 슬롯을 거치지 않고 연습봇과 즉시 매칭 (사람이 first)
	VsBot bool `json:"vsBot,omitempty"`
	// Room 방 코드. 생략 = 공용 매칭, "NEW" = 새 사설 방, 그 외 = 해당 코드의 방
	Room string `json:"room,omitempty"`
}

type NBRejoinGamePayload struct {
	SessionID string `json:"sessionId"`
}

// NBSetSecretPayload 비밀 숫자 정하기 (setup 단계, 아직 안 정했을 때만)
type NBSetSecretPayload struct {
	Secret string `json:"secret"`
}

// NBGuessPayload 추리 (play 단계, 내 차례)
type NBGuessPayload struct {
	Guess string `json:"guess"`
}

// ==================== 서버 → 클라이언트 payload ====================

// NBGameStatePayload 게임 스냅샷. 수신자별로 다르다.
// 상대의 비밀 숫자는 어떤 필드에도 싣지 않는다 (종료 시 nb_game_over 로만 공개).
type NBGameStatePayload struct {
	GameID      string  `json:"gameId"`
	YourSide    NBSide  `json:"yourSide"`
	CurrentSide NBSide  `json:"currentSide"`
	FirstName   string  `json:"firstName"`
	SecondName  string  `json:"secondName"`
	Phase       NBPhase `json:"phase"` // "setup" | "play" | "game_over"

	Digits    int `json:"digits"`
	MaxRounds int `json:"maxRounds"`
	Round     int `json:"round"`

	// 내 비밀 숫자. 아직 안 정했으면 키 자체가 없다.
	YourSecret    *string `json:"yourSecret,omitempty"`
	YouReady      bool    `json:"youReady"`
	OpponentReady bool    `json:"opponentReady"`

	// 항상 배열로 보낸다 (nil 슬라이스 금지)
	YourGuesses     []NBGuess `json:"yourGuesses"`
	OpponentGuesses []NBGuess `json:"opponentGuesses"`

	YouSolved      bool `json:"youSolved"`
	OpponentSolved bool `json:"opponentSolved"`

	OpponentConnected bool `json:"opponentConnected"`
}

// NBEventPayload 연출용 이벤트
type NBEventPayload struct {
	Kind    string `json:"kind"`           // "joined" | "secret_set" | "guessed" | "game_over"
	Seat    NBSide `json:"seat,omitempty"` // 행동한 자리 (무승부 종료는 생략)
	Name    string `json:"name"`
	Message string `json:"message"`
}

// NBGameOverPayload 게임 종료. 두 비밀 숫자를 공개한다.
type NBGameOverPayload struct {
	Winner     NBSide `json:"winner"` // "" 는 무승부
	WinnerName string `json:"winnerName"`
	Reason     string `json:"reason"` // "solved" | "both_solved" | "max_rounds" | "forfeit"
	// 몰수로 끝났고 아직 안 정한 쪽은 ""
	FirstSecret  string `json:"firstSecret"`
	SecondSecret string `json:"secondSecret"`
	Rounds       int    `json:"rounds"` // 추리가 오간 라운드 수
}
