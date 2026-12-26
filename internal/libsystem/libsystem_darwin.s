#include "textflag.h"

// One trampoline and its address for each function: the linker resolves the
// function at load time (go:cgo_import_dynamic in libsystem_darwin.go), and
// syscall.syscall6X calls the trampoline with the C calling convention. The same
// text assembles for arm64 and amd64.

TEXT dlsym_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_dlsym(SB)
GLOBL	·dlsym(SB), RODATA, $8
DATA	·dlsym(SB)/8, $dlsym_trampoline<>(SB)

TEXT malloc_size_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_malloc_size(SB)
GLOBL	·mallocSize(SB), RODATA, $8
DATA	·mallocSize(SB)/8, $malloc_size_trampoline<>(SB)

TEXT ntp_adjtime_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_ntp_adjtime(SB)
GLOBL	·ntpAdjtime(SB), RODATA, $8
DATA	·ntpAdjtime(SB)/8, $ntp_adjtime_trampoline<>(SB)
