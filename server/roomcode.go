package server

import (
	"math/rand"
	"strings"
)

// ==================== 방 코드 (사설 로비) ====================
//
// 친구끼리만 모이는 사설 방의 초대 코드. join payload 의 선택 필드 room 으로
// 들어오며, 생략하면 기존 공용 로비 그대로다 (하위 호환). 모든 게임 허브가
// 이 헬퍼를 쓴다. 다인 게임은 시작 전 방(privateLobbies)과 진행 중 코드
// (activeCodes)를 나눠 들고, 2인 게임은 privateRooms 하나로 관리한다.

const (
	// roomCodeAlphabet 대문자·숫자 — 혼동 문자 I/O/0/1 제외 (프론트와 공유)
	roomCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	roomCodeLen      = 4

	// roomCodeNew join payload 의 예약어 — 서버가 코드를 발급해 새 사설 방을
	// 만든다. 3자라 실제 코드(4자)와 충돌하지 않는다.
	roomCodeNew = "NEW"

	// roomFullMsg 2인 사설 방에 세 번째로 들어온 사람에게 보낸다 (2인 게임은 관전이 없다)
	roomFullMsg = "이미 두 명이 들어간 방입니다"

	// roomCodeInvalidMsg 4자 코드가 아닌 값으로 사설 방에 들어오려 할 때 보낸다.
	// 공용 매칭으로 돌리면 친구를 기다리던 사람이 모르는 사람과 붙으므로 거절한다.
	roomCodeInvalidMsg = "방 코드가 올바르지 않습니다"
)

// normalizeRoomCode 입력 코드 정규화 — 앞뒤 공백 제거·대문자화.
// 대소문자 무시 입력의 근거다. 빈 문자열은 공용 로비를 뜻한다.
func normalizeRoomCode(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// generateRoomCode 미사용 4자 코드 생성. taken 은 현재 사용 중인 코드 집합.
// 32^4(백만+) 조합이라 충돌 재시도는 사실상 즉시 끝난다.
// rng 는 부르는 쪽 고루틴만 쓰는 것이어야 한다 (rand.Rand 는 동시 호출에 안전하지 않다).
func generateRoomCode(rng *rand.Rand, taken map[string]bool) string {
	for {
		b := make([]byte, roomCodeLen)
		for i := range b {
			b[i] = roomCodeAlphabet[rng.Intn(len(roomCodeAlphabet))]
		}
		if code := string(b); !taken[code] {
			return code
		}
	}
}

// takenCodes privateLobbies(code → room)의 키 집합 — generateRoomCode 입력용
func takenCodes[T any](lobbies map[string]T) map[string]bool {
	taken := make(map[string]bool, len(lobbies))
	for code := range lobbies {
		taken[code] = true
	}
	return taken
}

// resolveRoomCode join payload 의 room 값을 방 코드로 바꾼다. "NEW" 면 rooms 에
// 없는 코드를 새로 발급하고, 빈 문자열은 그대로 돌려준다 (공용 매칭). 코드 형식이
// 아니면 false. 클라이언트가 보낸 긴 문자열이 방 이름이나 로그로 남지 않게 한다.
func resolveRoomCode[T any](roomField string, rooms map[string]T) (code string, ok bool) {
	code = normalizeRoomCode(roomField)
	if !validRoomField(code) {
		return "", false
	}
	if code == roomCodeNew {
		code = generateRoomCode(rand.New(rand.NewSource(rand.Int63())), takenCodes(rooms))
	}
	return code, true
}

// validRoomField join payload 의 room 으로 받을 수 있는 값인지 (생략·"NEW"·4자 코드).
// 모든 허브가 자리를 만들기 전에 확인한다.
func validRoomField(roomField string) bool {
	code := normalizeRoomCode(roomField)
	return code == "" || code == roomCodeNew || isRoomCode(code)
}

// isRoomCode 발급하는 코드와 같은 형식인지 (4자, 혼동 문자 제외)
func isRoomCode(code string) bool {
	if len(code) != roomCodeLen {
		return false
	}
	for _, c := range code {
		if !strings.ContainsRune(roomCodeAlphabet, c) {
			return false
		}
	}
	return true
}
