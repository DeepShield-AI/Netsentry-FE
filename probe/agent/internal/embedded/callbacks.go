//go:build embedded_capture

package embedded

/*
#include <stdint.h>
*/
import "C"
import (
	"sync/atomic"
	"unsafe"

	"netsentry/probe/agent/internal/ipc"
)

// handler is the global Handler that receives callbacks from Rust capture.
// Set via SetHandler before starting the capture engine.
var handler atomic.Pointer[ipc.Handler]

// SetHandler registers the dispatcher (ipc.Handler) that will receive
// packet and flow callbacks from the embedded Rust capture engine.
// Must be called before CaptureEngine.Start().
func SetHandler(h ipc.Handler) {
	handler.Store(&h)
}

//export goOnPacket
func goOnPacket(
	srcIP *C.uint8_t, dstIP *C.uint8_t,
	srcPort C.uint16_t, dstPort C.uint16_t,
	protocol C.uint8_t, isV6 C.uint8_t,
	tsNs C.uint64_t, origLen C.uint32_t,
	masterProto C.uint16_t, appProto C.uint16_t,
	category C.uint16_t, ndpiRisk C.uint64_t,
	payload *C.uint8_t, payloadLen C.uint32_t,
) {
	h := handler.Load()
	if h == nil {
		return
	}

	var pf ipc.PacketFrame
	pf.TsNs = uint64(tsNs)
	pf.OrigLen = uint32(origLen)
	pf.SrcPort = uint16(srcPort)
	pf.DstPort = uint16(dstPort)
	pf.Protocol = uint8(protocol)
	pf.IsV6 = isV6 != 0
	pf.MasterProto = uint16(masterProto)
	pf.AppProto = uint16(appProto)
	pf.Category = uint16(category)
	pf.NdpiRisk = uint64(ndpiRisk)

	// Copy IP addresses (16 bytes each) from C memory.
	copy(pf.SrcIP[:], unsafe.Slice((*byte)(unsafe.Pointer(srcIP)), 16))
	copy(pf.DstIP[:], unsafe.Slice((*byte)(unsafe.Pointer(dstIP)), 16))

	// Copy payload bytes from C memory (zero-copy would be unsafe as Rust
	// may reuse the buffer after this callback returns).
	if payloadLen > 0 && payload != nil {
		pf.Bytes = make([]byte, payloadLen)
		copy(pf.Bytes, unsafe.Slice((*byte)(unsafe.Pointer(payload)), payloadLen))
		pf.CapLen = uint16(payloadLen)
	}

	(*h).OnPacket(pf)
}

//export goOnFlow
func goOnFlow(
	srcIP *C.uint8_t, dstIP *C.uint8_t,
	srcPort C.uint16_t, dstPort C.uint16_t,
	protocol C.uint8_t, isV6 C.uint8_t,
	packets C.uint64_t, bytes C.uint64_t,
	firstSeenNs C.uint64_t, lastSeenNs C.uint64_t,
	masterProto C.uint16_t, appProto C.uint16_t,
	category C.uint16_t, ndpiRisk C.uint64_t,
	host *C.char, hostLen C.uint32_t,
) {
	h := handler.Load()
	if h == nil {
		return
	}

	var f ipc.FlowSnapshotFrame
	f.TsNs = uint64(lastSeenNs)
	f.SrcPort = uint16(srcPort)
	f.DstPort = uint16(dstPort)
	f.Protocol = uint8(protocol)
	f.IsV6 = isV6 != 0
	f.Packets = uint64(packets)
	f.Bytes = uint64(bytes)
	f.FirstSeenNs = uint64(firstSeenNs)
	f.LastSeenNs = uint64(lastSeenNs)
	f.MasterProto = uint16(masterProto)
	f.AppProto = uint16(appProto)
	f.Category = uint16(category)
	f.NdpiRisk = uint64(ndpiRisk)

	copy(f.SrcIP[:], unsafe.Slice((*byte)(unsafe.Pointer(srcIP)), 16))
	copy(f.DstIP[:], unsafe.Slice((*byte)(unsafe.Pointer(dstIP)), 16))

	if hostLen > 0 && host != nil {
		f.Host = C.GoStringN(host, C.int(hostLen))
	}

	(*h).OnFlowSnapshot(f)
}

//export goOnHeartbeat
func goOnHeartbeat(
	workerID C.uint32_t,
	rxPackets C.uint64_t, rxBytes C.uint64_t,
	ipcPushed C.uint64_t, ipcDrops C.uint64_t,
	flowCount C.uint64_t,
) {
	h := handler.Load()
	if h == nil {
		return
	}

	(*h).OnHeartbeat(ipc.HeartbeatFrame{
		WorkerID:  uint32(workerID),
		RxPackets: uint64(rxPackets),
		RxBytes:   uint64(rxBytes),
		IPCPushed: uint64(ipcPushed),
		IPCDrops:  uint64(ipcDrops),
		FlowCount: uint64(flowCount),
	})
}
