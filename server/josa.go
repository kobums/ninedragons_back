package server

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// 조사 고르기. 문구 틀에 "을(를)" 처럼 두 꼴을 함께 적어 두면 앞말의 받침을 보고
// 맞는 쪽만 남긴다. 화면에 "완두콩을(를) 심었습니다" 가 그대로 나가지 않게 한다.
//
//	josaf("%s님이 %s을(를) 냈습니다", "보리", "완두콩") → "보리님이 완두콩을 냈습니다"
//
// 지원하는 꼴: 을(를) · 은(는) · 이(가) · (으)로
var josaPattern = regexp.MustCompile(`을\(를\)|은\(는\)|이\(가\)|\(으\)로`)

// josaf 는 fmt.Sprintf 뒤에 조사를 고른다.
func josaf(format string, args ...any) string {
	return fixJosa(fmt.Sprintf(format, args...))
}

func fixJosa(s string) string {
	locs := josaPattern.FindAllStringIndex(s, -1)
	if locs == nil {
		return s
	}
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		b.WriteString(s[prev:loc[0]])
		final, rieul := lastSound(s[:loc[0]])
		switch s[loc[0]:loc[1]] {
		case "을(를)":
			b.WriteString(pick(final, "을", "를"))
		case "은(는)":
			b.WriteString(pick(final, "은", "는"))
		case "이(가)":
			b.WriteString(pick(final, "이", "가"))
		case "(으)로":
			// ㄹ 받침 뒤에는 "로" (예: 칼로)
			b.WriteString(pick(final && !rieul, "으로", "로"))
		}
		prev = loc[1]
	}
	b.WriteString(s[prev:])
	return b.String()
}

func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

// lastSound 는 조사 바로 앞말이 받침으로 끝나는지, 그 받침이 ㄹ 인지 알려 준다.
// 닫는 따옴표와 끝에 붙은 괄호 주석("왕자(5)")은 읽지 않는 말로 보고 건너뛴다.
func lastSound(s string) (final, rieul bool) {
	rs := []rune(s)
	i := len(rs) - 1
	for i >= 0 {
		r := rs[i]
		if r == ')' {
			depth := 0
			for ; i >= 0; i-- {
				if rs[i] == ')' {
					depth++
				} else if rs[i] == '(' {
					depth--
					if depth == 0 {
						i--
						break
					}
				}
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			break
		}
		i--
	}
	if i < 0 {
		return false, false
	}
	r := rs[i]
	switch {
	case r >= 0xAC00 && r <= 0xD7A3:
		jong := (r - 0xAC00) % 28
		return jong != 0, jong == 8
	case r >= '0' && r <= '9':
		// 영 일 이 삼 사 오 육 칠 팔 구 (10 단위의 0 은 "십")
		switch r {
		case '1', '7', '8':
			return true, true
		case '0', '3', '6':
			return true, false
		}
		return false, false
	}
	switch unicode.ToLower(r) {
	case 'l', 'r':
		return true, true
	case 'm', 'n':
		return true, false
	}
	return false, false
}
