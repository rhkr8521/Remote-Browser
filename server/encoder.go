package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Encoder는 GStreamer 인코더 하나와 그 앞단 색상 변환을 묶은 것이다.
type Encoder struct {
	Name        string
	Hardware    bool
	Element     string
	Chain       string // {W} {H} {KBPS} 자리에 값이 들어간다
	BitrateProp string // 비어 있으면 재생 중 비트레이트 변경 불가
	fps         float64
}

type VideoProfile struct {
	Enc       Encoder
	FPS       int
	MaxPixels int
	GPUNote   string   // GPU로 인코딩하지 않는 이유
	Fast      *Encoder // 서버가 버거울 때 해상도를 낮추기 전에 바꿔 쓸 설정
}

func encoders() []Encoder {
	threads := max(2, min(8, runtime.NumCPU()*2/3))
	// 색 정보를 명시해 브라우저가 원래 색(sRGB)으로 되돌리게 한다.
	conv := func(format string) string {
		return "rbconvert ! video/x-raw,format=" + format + ",width={W},height={H},pixel-aspect-ratio=1/1,colorimetry=(string)2:4:7:1" + stage + " ! "
	}
	x264 := func(preset string) string {
		return conv("I420") + "x264enc name=enc tune=zerolatency speed-preset=" + preset +
			fmt.Sprintf(" threads=%d", threads) + " key-int-max=600 vbv-buf-capacity=150 bitrate={KBPS}"
	}
	// 품질 값(target-usage)은 제조사마다 뜻이 다르다. Intel은 7이 가장 빠르지만
	// AMD는 4 이상에서 분석 단계가 켜져 절반 속도가 되므로 둘 다 재서 빠른 쪽을 쓴다.
	va := func(name, el string, usage int) Encoder {
		return Encoder{Name: name, Hardware: true, Element: el, BitrateProp: "bitrate",
			Chain: "vapostproc ! video/x-raw(memory:VAMemory),format=NV12,width={W},height={H},pixel-aspect-ratio=1/1" + stage + " ! " + el +
				fmt.Sprintf(" name=enc rate-control=cbr b-frames=0 ref-frames=1 key-int-max=600 target-usage=%d", usage) + " bitrate={KBPS}"}
	}
	nv := func(preset string) Encoder {
		return Encoder{Name: "nvenc", Hardware: true, Element: "nvh264enc", BitrateProp: "bitrate",
			Chain: conv("NV12") + "nvh264enc name=enc " + preset + " rc-mode=cbr zerolatency=true gop-size=600 bitrate={KBPS}"}
	}
	return []Encoder{
		nv("preset=p3 tune=ultra-low-latency"),
		nv("preset=low-latency-hq"), // 오래된 드라이버
		va("vaapi", "vah264enc", 7),
		va("vaapi", "vah264enc", 2),
		va("vaapi-lp", "vah264lpenc", 7),
		{Name: "v4l2", Hardware: true, Element: "v4l2h264enc",
			Chain: conv("I420") + "v4l2h264enc name=enc extra-controls=\"controls,repeat_sequence_header=1,video_bitrate={KBPS}000\" ! video/x-h264,level=(string)4.2"},
		{Name: "x264", Element: "x264enc", BitrateProp: "bitrate", Chain: x264("superfast")},
		{Name: "x264-fast", Element: "x264enc", BitrateProp: "bitrate", Chain: x264("ultrafast")},
	}
}

// stage는 앞뒤 단계를 다른 스레드로 나눈다. 캡처, 변환, 인코딩을 차례로 하면 4K에서
// 한 장에 16ms를 넘겨 60fps를 낼 수 없다. 지연이 쌓이지 않게 한 장만 담는다.
const stage = " ! queue max-size-buffers=1 max-size-bytes=0 max-size-time=0"

func (e Encoder) pipeline(src string, w, h, kbps int) string {
	s := fmt.Sprint
	return src + stage + " ! " + strings.NewReplacer("{W}", s(w), "{H}", s(h), "{KBPS}", s(kbps)).Replace(e.Chain) +
		" ! video/x-h264,profile=constrained-baseline ! h264parse config-interval=-1" +
		" ! video/x-h264,stream-format=byte-stream,alignment=au ! appsink name=sink sync=false max-buffers=4"
}

// measure는 1080p를 실제로 인코딩해 초당 프레임 수를 잰다.
func (e Encoder) measure() (float64, error) {
	src := "videotestsrc horizontal-speed=7 num-buffers=240 ! video/x-raw,format=BGRx,width=1920,height=1080,framerate=60/1"
	p, err := NewPipeline(e.pipeline(src, 1920, 1080, 8000))
	if err != nil {
		return 0, err
	}
	defer p.Close()
	deadline := time.Now().Add(5 * time.Second)
	var start time.Time
	n := 0
	for time.Now().Before(deadline) {
		f, err := p.Pull(200)
		if err != nil {
			if n == 0 {
				return 0, err
			}
			break
		}
		if f == nil {
			continue
		}
		if n == 0 {
			start = time.Now()
			deadline = start.Add(1500 * time.Millisecond)
		}
		n++
	}
	if n < 5 {
		return 0, errors.New(tr("프레임이 나오지 않음", "no frames produced"))
	}
	return float64(n-1) / time.Since(start).Seconds(), nil
}

// chooseEncoder는 장치 이름이 아니라 실측 속도로 인코더를 고른다. GPU 중 가장
// 빠른 것이 목표 프레임을 낼 수 있으면 GPU를, 아니면 CPU를 쓴다.
func chooseEncoder(want string, fps int) VideoProfile {
	need := func(e Encoder) float64 {
		if e.Hardware {
			return float64(fps) * 1.15 // CPU가 바빠도 속도가 거의 변하지 않는다
		}
		return float64(fps) * 1.6 // Chrome도 CPU를 쓰므로 여유를 둔다
	}
	profile := func(e Encoder, note string) VideoProfile {
		// 1080p에서 잰 속도이므로 낼 수 있는 만큼만 큰 화면을 허용한다.
		p := VideoProfile{Enc: e, FPS: fps, MaxPixels: int(1920 * 1080 * e.fps / need(e)), GPUNote: note}
		if p.MaxPixels < hdPixels {
			p.FPS = min(fps, 30)
		}
		p.MaxPixels = max(hdPixels, min(maxW*maxH, p.MaxPixels))
		if e.Name == "x264" {
			for _, f := range encoders() {
				if f.Name == "x264-fast" {
					p.Fast = &f
				}
			}
		}
		return p
	}
	measure := func(hw bool) (best *Encoder) {
		for _, e := range encoders() {
			if e.Hardware != hw || !gstHas(e.Element) || (want != "auto" && e.Name != want && !(want == "vaapi" && e.Name == "vaapi-lp")) {
				continue
			}
			v, err := e.measure()
			if err != nil {
				log.Printf(tr("인코더 %-10s 사용 불가 (%s)", "Encoder %-10s not usable (%s)"), e.Name, strings.TrimSpace(err.Error()))
				continue
			}
			e.fps = v
			log.Printf(tr("인코더 %-10s 1080p %.0f fps", "Encoder %-10s 1080p %.0f fps"), e.Name, v)
			if best == nil || v > best.fps {
				best = &e
			}
			// CPU는 화질이 좋은 순서라 충분히 빠른 첫 번째를 쓴다.
			if v >= need(e) && (!hw || v >= float64(fps)*3) {
				break
			}
		}
		return best
	}
	gpu := measure(true)
	if gpu != nil && (want != "auto" || gpu.fps >= need(*gpu)) {
		// NVIDIA를 연결하지 못해 내장 그래픽을 쓰는 경우에도 이유를 알린다.
		return profile(*gpu, os.Getenv("GPU_NOTE"))
	}
	cpu := measure(false)
	if cpu == nil {
		if want != "auto" {
			log.Printf(tr("ENCODER=%s 를 쓸 수 없어 자동 선택으로 바꿉니다", "ENCODER=%s cannot be used, choosing automatically"), want)
			return chooseEncoder("auto", fps)
		}
		if gpu == nil {
			log.Fatal(tr("사용할 수 있는 H.264 인코더가 없습니다", "No usable H.264 encoder"))
		}
		return profile(*gpu, "")
	}
	note := gpuNote(gpu)
	// CPU도 목표에 못 미치면 둘 중 빠른 쪽을 쓴다.
	if gpu != nil && cpu.fps < need(*cpu) && gpu.fps*1.4 > cpu.fps {
		return profile(*gpu, "")
	}
	return profile(*cpu, note)
}

// gpuMaker는 디버그 화면에 보여 줄 GPU 제조사 이름이다.
func gpuMaker(node string) string {
	drv, _ := os.Readlink("/sys/class/drm/" + filepath.Base(node) + "/device/driver")
	return map[string]string{"i915": "Intel", "xe": "Intel", "amdgpu": "AMD", "radeon": "AMD"}[filepath.Base(drv)]
}

func (e Encoder) maker() string {
	switch {
	case e.Name == "nvenc":
		return "NVIDIA"
	case strings.HasPrefix(e.Name, "vaapi"):
		return gpuMaker(renderNode())
	}
	return ""
}

// gpuNote는 GPU로 인코딩하지 않는 이유를 디버그 화면에 알려 준다.
func gpuNote(best *Encoder) string {
	if best != nil {
		return fmt.Sprintf("slow:%.0f", best.fps)
	}
	if note := os.Getenv("GPU_NOTE"); note != "" { // 호스트의 실행 명령이 알려 준 이유
		return note
	}
	for _, dev := range []string{"/dev/dri/renderD*", "/dev/nvidia[0-9]*"} {
		if m, _ := filepath.Glob(dev); len(m) > 0 {
			return "unsupported"
		}
	}
	return "none"
}
