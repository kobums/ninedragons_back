package server

import (
	"sort"
	"strconv"
	"time"
)

// ==================== 원카드 (One Card) 타입 ====================
//
// 2~6인 손패 털기. 트럼프 52장에 조커 2장을 더한 54장으로, 맨 위 카드와
// 무늬나 숫자가 같은 카드를 한 장씩 내 손패를 먼저 비우는 사람이 이긴다.
//
// 계약의 심장은 **낼 수 있는 카드 계산**(ocPlayable)이다. 서버 검증, 스냅샷의
// playable, 연습봇이 모두 이 함수 하나를 쓴다. 받을 카드(pendingDraw)가 쌓여
// 있을 때는 방어용 공격 카드만 낼 수 있고, 그 표는 oc_game.go 의 ocCanPlay 에
// 있다.

const (
	OCMinPlayers = 2
	OCMaxPlayers = 6

	// OCFillBotTarget oc_fill_bots 가 채우는 목표 인원 (채운 뒤 즉시 시작)
	OCFillBotTarget = 4

	// OCDeckSize 트럼프 52장 + 조커 2장
	OCDeckSize = 54
)

// OCCard 카드 코드 (와이어 값, 프런트와 공유).
// 무늬 한 글자(S·H·D·C) + 숫자 1~13 (1=A, 11=J, 12=Q, 13=K). 조커는 JB·JC.
type OCCard string

const (
	OCJokerBlack OCCard = "JB" // 흑백 조커 (5장 공격)
	OCJokerColor OCCard = "JC" // 컬러 조커 (7장 공격)
)

// 무늬 값 (와이어 값)
const (
	OCSuitSpade   = "S"
	OCSuitHeart   = "H"
	OCSuitDiamond = "D"
	OCSuitClub    = "C"
)

// ocSuits 무늬의 정렬 순서 (손패 정렬·덱 생성 공용)
var ocSuits = []string{OCSuitSpade, OCSuitHeart, OCSuitDiamond, OCSuitClub}

// 특수 숫자
const (
	ocRankAce   = 1
	ocRankTwo   = 2
	ocRankSeven = 7
	ocRankJack  = 11
	ocRankQueen = 12
	ocRankKing  = 13
)

// ocIsJoker 조커 두 장 중 하나인지
func ocIsJoker(c OCCard) bool {
	return c == OCJokerBlack || c == OCJokerColor
}

// ocSuit 카드의 무늬 ("" 조커 또는 잘못된 코드)
func ocSuit(c OCCard) string {
	if ocIsJoker(c) || len(c) < 2 {
		return ""
	}
	s := string(c[:1])
	if !ocValidSuit(s) {
		return ""
	}
	return s
}

// ocRank 카드의 숫자 1~13 (0 조커 또는 잘못된 코드)
func ocRank(c OCCard) int {
	if ocSuit(c) == "" {
		return 0
	}
	n, err := strconv.Atoi(string(c[1:]))
	if err != nil || n < 1 || n > 13 {
		return 0
	}
	return n
}

// ocValidSuit 네 무늬 중 하나인지
func ocValidSuit(s string) bool {
	for _, suit := range ocSuits {
		if suit == s {
			return true
		}
	}
	return false
}

// ocAttackValue 공격 카드의 값 (받게 하는 장수). 공격 카드가 아니면 0.
// 2 → 2장, A → 3장, 흑백 조커 → 5장, 컬러 조커 → 7장.
func ocAttackValue(c OCCard) int {
	switch {
	case c == OCJokerColor:
		return 7
	case c == OCJokerBlack:
		return 5
	}
	switch ocRank(c) {
	case ocRankAce:
		return 3
	case ocRankTwo:
		return 2
	}
	return 0
}

// ocMakeCard 무늬와 숫자로 카드 코드를 만든다
func ocMakeCard(suit string, rank int) OCCard {
	return OCCard(suit + strconv.Itoa(rank))
}

// ocFullDeck 섞기 전 54장 (S1…S13, H…, D…, C…, JB, JC)
func ocFullDeck() []OCCard {
	deck := make([]OCCard, 0, OCDeckSize)
	for _, suit := range ocSuits {
		for rank := 1; rank <= 13; rank++ {
			deck = append(deck, ocMakeCard(suit, rank))
		}
	}
	return append(deck, OCJokerBlack, OCJokerColor)
}

// ocSortKey 손패 정렬 키. 무늬 S,H,D,C 순, 같은 무늬는 숫자 오름차순,
// 조커는 맨 뒤(JB, JC).
func ocSortKey(c OCCard) int {
	switch c {
	case OCJokerBlack:
		return 1000
	case OCJokerColor:
		return 1001
	}
	suit := ocSuit(c)
	for i, s := range ocSuits {
		if s == suit {
			return i*100 + ocRank(c)
		}
	}
	return 2000
}

// ocSortedCodes 정렬한 카드 코드 사본. 빈 손패도 nil 이 아니라 [] 다.
func ocSortedCodes(cards []OCCard) []string {
	sorted := append([]OCCard{}, cards...)
	sort.SliceStable(sorted, func(i, j int) bool { return ocSortKey(sorted[i]) < ocSortKey(sorted[j]) })
	out := make([]string, 0, len(sorted))
	for _, c := range sorted {
		out = append(out, string(c))
	}
	return out
}

// ocSuitName 무늬의 한글 이름 (이벤트 문구용)
func ocSuitName(suit string) string {
	switch suit {
	case OCSuitSpade:
		return "스페이드"
	case OCSuitHeart:
		return "하트"
	case OCSuitDiamond:
		return "다이아"
	case OCSuitClub:
		return "클로버"
	}
	return ""
}

// ocSuitSymbol 무늬 기호
func ocSuitSymbol(suit string) string {
	switch suit {
	case OCSuitSpade:
		return "♠"
	case OCSuitHeart:
		return "♥"
	case OCSuitDiamond:
		return "♦"
	case OCSuitClub:
		return "♣"
	}
	return ""
}

// ocCardLabel 이벤트 문구에 쓰는 카드 이름 ("♥7", "♠A", "흑백 조커")
func ocCardLabel(c OCCard) string {
	switch c {
	case OCJokerBlack:
		return "흑백 조커"
	case OCJokerColor:
		return "컬러 조커"
	}
	rank := ocRank(c)
	label := strconv.Itoa(rank)
	switch rank {
	case ocRankAce:
		label = "A"
	case ocRankJack:
		label = "J"
	case ocRankQueen:
		label = "Q"
	case ocRankKing:
		label = "K"
	}
	return ocSuitSymbol(ocSuit(c)) + label
}

// OCPhase 게임 진행 단계
type OCPhase string

const (
	OCPhaseWaiting  OCPhase = "waiting"
	OCPhaseTurn     OCPhase = "turn" // 차례인 사람이 카드를 내거나 받는다
	OCPhaseGameOver OCPhase = "game_over"
)

// OCMessageType 원카드 메시지 타입
type OCMessageType string

const (
	// 클라이언트 → 서버
	OCMsgJoinGame OCMessageType = "oc_join_game"
	OCMsgFillBots OCMessageType = "oc_fill_bots"
	OCMsgStart    OCMessageType = "oc_start"
	OCMsgRejoin   OCMessageType = "oc_rejoin"
	OCMsgPlay     OCMessageType = "oc_play"
	OCMsgDraw     OCMessageType = "oc_draw"
	OCMsgReact    OCMessageType = "oc_react"

	// 서버 → 클라이언트
	OCMsgPlayerJoined       OCMessageType = "oc_player_joined"
	OCMsgSpectateJoined     OCMessageType = "oc_spectate_joined"
	OCMsgGameState          OCMessageType = "oc_game_state"
	OCMsgEvent              OCMessageType = "oc_event"
	OCMsgGameOver           OCMessageType = "oc_game_over"
	OCMsgPlayerDisconnected OCMessageType = "oc_player_disconnected"
	OCMsgPlayerReconnected  OCMessageType = "oc_player_reconnected"
	OCMsgSessionExpired     OCMessageType = "oc_session_expired"
	OCMsgError              OCMessageType = "oc_error"
)

// lastAction.kind 값
const (
	OCActionPlay    = "play"
	OCActionDraw    = "draw"
	OCActionPenalty = "penalty"
)

// OCPlayer 게임 참가자 (순수 상태. 연결 매핑은 허브의 ocRoom 담당)
type OCPlayer struct {
	Seat int
	Name string
	Hand []OCCard
}

// handIndex 손패에서 해당 카드의 인덱스 (-1 없음)
func (p *OCPlayer) handIndex(c OCCard) int {
	for i, card := range p.Hand {
		if card == c {
			return i
		}
	}
	return -1
}

// OCGameEvent 순수 규칙이 쌓는 연출 이벤트. 허브가 DrainEvents 로 꺼내
// oc_event 로 방송한다 (손패 내용을 담지 않는다).
type OCGameEvent struct {
	Kind    string
	Seat    int // -1 없음
	Message string
}

// OCGame 원카드 게임 상태 (순수, 허브 비의존)
type OCGame struct {
	ID      string
	Players []*OCPlayer
	Phase   OCPhase

	// Deck 남은 덱 (맨 앞이 맨 위). 내용은 어떤 스냅샷에도 실리지 않는다.
	Deck []OCCard
	// Discard 버린 더미. 마지막 원소가 맨 위 카드이고 그것만 공개된다.
	Discard []OCCard

	CurrentSeat int // 차례 좌석 (-1 없음)
	Direction   int // 1 시계 방향(좌석 번호 증가), -1 반대

	// ActiveSuit 지금 맞춰야 하는 무늬. 일반 카드는 그 카드의 무늬, 7 은 고른
	// 무늬, 조커가 맨 위면 "" (받을 카드가 없을 때 아무 카드나 낼 수 있다).
	ActiveSuit string
	// PendingDraw 공격이 쌓여 다음 사람이 받아야 하는 장수 (없으면 0)
	PendingDraw int

	WinnerSeat int // 손패를 먼저 비운 좌석 (-1 미정)
	Ready      bool
	StartedAt  time.Time

	// Turns 지금까지 끝난 차례 수 (카드 내기·받기 한 번이 한 차례)
	Turns int

	LastAction *OCLastActionView // 마지막 행동 요약 (스냅샷 lastAction)

	// StateSeq 차례가 새로 열릴 때마다 +1. 허브가 마감 타이머를 다시 걸지
	// 판단하는 근거다 (K 로 같은 사람이 이어 해도 올라간다).
	StateSeq int
	// AfkSeq 마감 타이머 일련번호 (뒤늦은 발화 무시용, 허브가 관리)
	AfkSeq int
	// Deadline 현재 차례의 마감 시각 (unixMillis, 스냅샷 노출용)
	Deadline int64

	events []OCGameEvent
}

// OCClient 원카드 클라이언트 연결
type OCClient struct {
	wsClient
	Hub  *OCHub
	Seat int
}

// OCMessage 메시지 봉투
type OCMessage struct {
	Type    OCMessageType `json:"type"`
	Payload interface{}   `json:"payload,omitempty"`
}

// ==================== 클라이언트 → 서버 payload ====================

type OCJoinGamePayload struct {
	Name string `json:"name"`
	// Room 선택 필드. ""(생략)=공용 로비, "NEW"=새 사설 방 생성(코드 발급),
	// 4자 코드=해당 사설 방 입장 (없으면 그 코드로 새로 생성)
	Room string `json:"room,omitempty"`
}

type OCRejoinPayload struct {
	SessionID string `json:"sessionId"`
}

// OCPlayPayload 카드 한 장 내기. Suit 는 7 을 낼 때만 필수다.
type OCPlayPayload struct {
	Card string `json:"card"`
	Suit string `json:"suit,omitempty"`
}

type OCReactPayload struct {
	Emoji string `json:"emoji"`
}

// ==================== 서버 → 클라이언트 payload ====================

// OCPlayerView 좌석별 공개 정보. 손패는 장수(handCount)만 싣는다.
// 좌석 0·손패 0 유실 방지를 위해 omitempty 금지.
type OCPlayerView struct {
	Seat      int    `json:"seat"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Bot       bool   `json:"bot"`
	HandCount int    `json:"handCount"`
}

// OCLastActionView 마지막 행동 요약.
// play 는 card (7 이면 고른 suit 도), draw·penalty 는 받은 장수 count 를 싣는다.
type OCLastActionView struct {
	Seat  int    `json:"seat"`
	Kind  string `json:"kind"`
	Card  string `json:"card,omitempty"`
	Count int    `json:"count,omitempty"`
	Suit  string `json:"suit,omitempty"`
}

// OCRankingView 종료 순위 한 줄. 종료 뒤에는 남은 손패를 공개한다.
type OCRankingView struct {
	Seat      int      `json:"seat"`
	Name      string   `json:"name"`
	HandCount int      `json:"handCount"`
	Hand      []string `json:"hand"`
}

// OCResultView 종료 결과 (게임 중에는 null)
type OCResultView struct {
	WinnerSeat int             `json:"winnerSeat"`
	Ranking    []OCRankingView `json:"ranking"`
}

// OCGameStatePayload 개인화된 전체 게임 스냅샷. 모든 상태 변경 후 좌석마다
// 따로 만들어 보낸다. 재접속 복원도 같은 페이로드를 쓴다.
//
// 은닉:
//   - YourHand 는 본인에게만 실린다. 포인터라 타인·관전자의 raw JSON 에는
//     키 자체가 없다 (본인이 빈손이면 null 이 아니라 []).
//   - 덱 내용은 어디에도 없다. deckLeft 장수와 맨 위 카드(top)만 공개된다.
//   - Playable 은 차례인 본인에게만 채워지고 그 밖에는 [] 다 (항상 배열).
type OCGameStatePayload struct {
	GameID   string  `json:"gameId"`
	RoomCode string  `json:"roomCode"`
	Phase    OCPhase `json:"phase"`
	HostSeat int     `json:"hostSeat"`
	YourSeat int     `json:"yourSeat"` // 관전자는 -1
	// Spectators 관전자 수 (참가자·관전자 모두 표시용)
	Spectators int `json:"spectators"`
	// EndsAt 현재 차례의 마감 시각 (unixMillis, 그 외 0)
	EndsAt      int64 `json:"endsAt"`
	CurrentSeat int   `json:"currentSeat"`
	Direction   int   `json:"direction"` // 1 | -1
	DeckLeft    int   `json:"deckLeft"`
	// Top 맨 위 카드 코드 (시작 전은 "")
	Top         string            `json:"top"`
	ActiveSuit  string            `json:"activeSuit"`
	PendingDraw int               `json:"pendingDraw"`
	YourHand    *[]string         `json:"yourHand,omitempty"`
	Playable    []string          `json:"playable"`
	Players     []OCPlayerView    `json:"players"`
	LastAction  *OCLastActionView `json:"lastAction"`
	Result      *OCResultView     `json:"result"`
}

// OCEventPayload 연출용 이벤트. 손패 내용을 담지 않으며 전원에게 동일하게
// 간다. Seat 은 좌석 0 유실 방지를 위해 포인터로 생략을 표현한다.
type OCEventPayload struct {
	Kind    string `json:"kind"`
	Seat    *int   `json:"seat,omitempty"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message"`
}

// OCGameOverPayload 게임 종료 발표
type OCGameOverPayload struct {
	WinnerSeat int             `json:"winnerSeat"`
	WinnerName string          `json:"winnerName"`
	Ranking    []OCRankingView `json:"ranking"`
}

type OCPlayerDisconnectedPayload struct {
	Seat         int    `json:"seat"`
	Name         string `json:"name"`
	GraceSeconds int    `json:"graceSeconds"`
}

type OCPlayerReconnectedPayload struct {
	Seat int    `json:"seat"`
	Name string `json:"name"`
}

type OCErrorPayload struct {
	Message string `json:"message"`
}
