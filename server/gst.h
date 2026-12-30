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
