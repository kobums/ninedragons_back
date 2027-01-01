package server

import (
	"math"
	"time"
)

// rematchTimer 판이 끝난 뒤의 재대결 창. 닫히는 시각을 함께 들고 있어,
// 끊겼다 돌아온 사람에게 남은 시간을 알려 준다.
type rematchTimer struct {
	*time.Timer
	closesAt time.Time
}

// openRematchWindow 재대결 창을 연다. 신청 없이 rematchWindow 가 지나면 onClose 를 부른다.
func openRematchWindow(onClose func()) *rematchTimer {
	return &rematchTimer{
		Timer:    time.AfterFunc(rematchWindow, onClose),
		closesAt: time.Now().Add(rematchWindow),
	}
}

// RematchStatusPayload 끝난 판으로 돌아온 사람에게 보내는 재대결 창의 상태
type RematchStatusPayload struct {
	SecondsLeft       int  `json:"secondsLeft"`
	YouRequested      bool `json:"youRequested"`
	OpponentRequested bool `json:"opponentRequested"`
}

func (t *rematchTimer) status(you, opponent bool) RematchStatusPayload {
	left := 0
	if t != nil {
		left = max(0, int(math.Ceil(time.Until(t.closesAt).Seconds())))
	}
	return RematchStatusPayload{SecondsLeft: left, YouRequested: you, OpponentRequested: opponent}
}
