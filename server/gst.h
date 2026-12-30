#pragma once
#include <stdint.h>
#include <stddef.h>

typedef struct Pipe Pipe;

void     pipe_init(void);
Pipe    *pipe_new(const char *desc, char **err);
// 1: 프레임 수신, 0: 시간 초과, -1: 오류 또는 종료
int      pipe_pull(Pipe *p, int timeout_ms, void **data, size_t *size, uint64_t *time_ns);
void     pipe_set_int(Pipe *p, const char *prop, int value);
void     pipe_keyframe(Pipe *p);
char    *pipe_error(Pipe *p);
void     pipe_free(Pipe *p);
int      pipe_has_element(const char *name);
void     convert_register(void);

// 화면이 바뀌지 않은 프레임을 인코딩하지 않고 건너뛴다 (이름이 screen인 캡처 요소에만 적용)
void     skip_enable(int on);
void     skip_dirty(void);     // 화면이 바뀌었다
uint64_t skip_count(void);     // 지금까지 건너뛴 프레임
