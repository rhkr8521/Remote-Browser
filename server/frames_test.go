package main

import (
	"os"
	"strings"
	"testing"
)

// 고해상도 모니터에서도 폴더 창의 닫기 단추를 누를 수 있게 제목 표시줄이 커져야 한다.
func TestFrameConfig(t *testing.T) {
	b, err := os.ReadFile("../docker/openbox.xml")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		scale       float64
		theme, size string
	}{{1, "remote-browser", "10"}, {1.25, "remote-browser", "13"}, {2, "remote-browser-2x", "20"}} {
		s := string(frameConfig(b, c.scale))
		if !strings.Contains(s, "<name>"+c.theme+"</name>") || strings.Count(s, "<size>"+c.size+"</size>") != 2 {
			t.Errorf("%v배: 테마나 글자 크기가 바뀌지 않음", c.scale)
		}
		if _, err := os.Stat("../docker/themes/" + c.theme + "/openbox-3/close.xbm"); err != nil {
			t.Error(err)
		}
	}
}
