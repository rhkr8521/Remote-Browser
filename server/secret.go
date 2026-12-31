package main

/*
#include <stdlib.h>
#include <string.h>

// 환경 변수를 지워도 처음 받은 값은 /proc/<pid>/environ에 남는다. 값이 있던 자리를 덮어쓴다.
static void wipe_env(const char *name) {
	char *v = getenv(name);
	if (v) explicit_bzero(v, strlen(v));
}
*/
import "C"

import (
	"os"
	"unsafe"
)

// takeSecret은 환경 변수의 값을 꺼내고 흔적을 지운다. 컨테이너를 root가 아닌 사용자로
// 시작하면 원격 Chrome도 같은 사용자여서, 그대로 두면 주소창에서 file:///proc/... 로 읽을 수 있다.
func takeSecret(name string) string {
	v := os.Getenv(name)
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	C.wipe_env(n)
	os.Unsetenv(name)
	return v
}
