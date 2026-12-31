// 화면을 주고받는 공유 메모리를 다른 사용자가 읽지 못하게 한다. Chrome과 화면 캡처는 가상 화면이 다른
// 사용자로 돌 때를 위해 모두에게 여는데, 그러면 같은 컨테이너의 앱과 다른 계정도 화면을 볼 수 있다.
// 모두에게 준 권한을 그룹에만 준다. 화면을 맡는 프로그램은 그 그룹에 들어 있다. LD_PRELOAD로 쓴다.
#define _GNU_SOURCE
#include <sys/shm.h>
#include <sys/syscall.h>
#include <unistd.h>

int shmget(key_t key, size_t size, int flags) {
    flags = (flags & ~07) | (flags & 07) << 3;
    return syscall(SYS_shmget, key, size, flags);
}

int shmctl(int id, int cmd, struct shmid_ds *buf) {
    if (cmd == IPC_SET && buf) {
        struct shmid_ds own = *buf;
        own.shm_perm.mode = (own.shm_perm.mode & ~07) | (own.shm_perm.mode & 07) << 3;
        return syscall(SYS_shmctl, id, cmd, &own);
    }
    return syscall(SYS_shmctl, id, cmd, buf);
}
