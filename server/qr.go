package main

import (
	"fmt"
	"net/url"
	"strings"

	"rsc.io/qr"
)

// printTOTP는 인증 앱으로 찍을 QR과, 찍을 수 없을 때 직접 넣을 키를 보여 준다.
func printTOTP(link string) int {
	u, err := url.Parse(link)
	if err != nil {
		return 1
	}
	code, err := qr.Encode(link, qr.L)
	if err != nil {
		return 1
	}
	fmt.Print(drawQR(code))
	var key []string
	for s := u.Query().Get("secret"); s != ""; s = s[min(4, len(s)):] {
		key = append(key, s[:min(4, len(s))])
	}
	fmt.Println("key=" + strings.Join(key, " "))
	return 0
}

// drawQR은 글자 한 칸에 위아래 두 점을 그린다. 터미널의 배경색과 상관없이 찍히도록 색을 직접 정한다.
func drawQR(code *qr.Code) string {
	const quiet = 2
	var b strings.Builder
	for y := -quiet; y < code.Size+quiet; y += 2 {
		b.WriteString("  \x1b[38;5;16;48;5;231m")
		for x := -quiet; x < code.Size+quiet; x++ {
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			b.WriteString(map[[2]bool]string{{false, false}: " ", {true, false}: "▀", {false, true}: "▄", {true, true}: "█"}[[2]bool{top, bottom}])
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}
