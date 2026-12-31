package main

import "strings"

// 기록은 서버의 언어로 남긴다. 한국어가 아니면 모두 영어다.
var korean = strings.HasPrefix(env("LOG_LANG", env("BROWSER_LANG", "ko")), "ko")

func tr(ko, en string) string {
	if korean {
		return ko
	}
	return en
}
