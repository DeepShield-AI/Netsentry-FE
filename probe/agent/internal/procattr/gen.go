package procattr

//go:generate go run github.com/cilium/ebpf/cmd/bpf2go -cc clang -cflags "-O2 -g -D__TARGET_ARCH_x86" -target amd64 sockTrace bpf/sock_trace.bpf.c -- -I bpf -I /usr/include/bpf
