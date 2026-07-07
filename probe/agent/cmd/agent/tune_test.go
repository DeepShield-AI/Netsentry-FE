package main

import (
	"testing"
)

func TestComputeTuning_1G(t *testing.T) {
	hw := HWProfile{
		NICSpeedMbps: 1000,
		NICQueues:    4,
		CPUCores:     4,
		TotalRAMMB:   8192,
		ShmFreeMB:    4096,
	}
	r := ComputeTuning(hw)
	// 4 cores - 1 reserved = 3 workers (NIC has 4 queues, not the bottleneck)
	if r.Workers != 3 {
		t.Errorf("workers: got %d, want 3 (4 cores - 1 reserved)", r.Workers)
	}
	if r.ReservedCores != 1 {
		t.Errorf("reserved_cores: got %d, want 1", r.ReservedCores)
	}
	if r.RingCapacity < 8192 {
		t.Errorf("ring_capacity too small: %d", r.RingCapacity)
	}
	if r.BlockCount < 16 {
		t.Errorf("block_count too small: %d", r.BlockCount)
	}
	t.Logf("1G result: %+v", r)
}

func TestComputeTuning_10G(t *testing.T) {
	hw := HWProfile{
		NICSpeedMbps: 10000,
		NICQueues:    8,
		CPUCores:     16,
		TotalRAMMB:   65536,
		ShmFreeMB:    32768,
		DataDiskMB:   500000,
	}
	r := ComputeTuning(hw)
	// 16 cores - 4 reserved = 12 available, capped by NIC queues (8)
	if r.Workers != 8 {
		t.Errorf("workers: got %d, want 8 (capped by NIC queues)", r.Workers)
	}
	if r.ReservedCores < 2 {
		t.Errorf("reserved_cores: got %d, want >=2", r.ReservedCores)
	}
	// At 10G, we expect ring_capacity >= 65536 to prevent the 97% drop scenario.
	if r.RingCapacity < 65536 {
		t.Errorf("ring_capacity too small for 10G: %d (need >=65536)", r.RingCapacity)
	}
	if r.BlockCount < 128 {
		t.Errorf("block_count too small for 10G: %d (need >=128)", r.BlockCount)
	}
	if r.FlowTableSizePerCore < 65536 {
		t.Errorf("flow_table too small for 10G: %d", r.FlowTableSizePerCore)
	}
	shmPerWorkerMB := r.RingCapacity * r.RingSlotSize / (1024 * 1024)
	totalShmMB := shmPerWorkerMB * r.Workers
	if totalShmMB > hw.ShmFreeMB*7/10 {
		t.Errorf("total SHM %d MB exceeds 70%% of available %d MB", totalShmMB, hw.ShmFreeMB)
	}
	t.Logf("10G result: %+v (SHM total: %d MB)", r, totalShmMB)
}

func TestComputeTuning_25G(t *testing.T) {
	hw := HWProfile{
		NICSpeedMbps: 25000,
		NICQueues:    16,
		CPUCores:     32,
		TotalRAMMB:   131072,
		ShmFreeMB:    65536,
		DataDiskMB:   2000000,
	}
	r := ComputeTuning(hw)
	if r.RingCapacity < 131072 {
		t.Errorf("ring_capacity too small for 25G: %d", r.RingCapacity)
	}
	if r.BlockCount < 192 {
		t.Errorf("block_count for 25G: got %d, want >=192", r.BlockCount)
	}
	t.Logf("25G result: %+v", r)
}

func TestComputeTuning_40G(t *testing.T) {
	hw := HWProfile{
		NICSpeedMbps: 40000,
		NICQueues:    32,
		CPUCores:     64,
		TotalRAMMB:   262144,
		ShmFreeMB:    131072,
		DataDiskMB:   4000000,
	}
	r := ComputeTuning(hw)
	// 64 cores - 16 reserved = 48 available, capped by NIC (32), then hard cap 24
	if r.Workers > 24 {
		t.Errorf("workers: got %d, want <=24 (hard cap)", r.Workers)
	}
	if r.Workers < 16 {
		t.Errorf("workers: got %d, want >=16 for 40G", r.Workers)
	}
	if r.ReservedCores < 8 {
		t.Errorf("reserved_cores: got %d, want >=8 for 64-core machine", r.ReservedCores)
	}
	if r.RingCapacity < 131072 {
		t.Errorf("ring_capacity too small for 40G: %d", r.RingCapacity)
	}
	if r.BlockCount < 256 {
		t.Errorf("block_count for 40G: got %d, want >=256", r.BlockCount)
	}
	t.Logf("40G result: %+v", r)
}

func TestComputeTuning_ShmBound(t *testing.T) {
	// With very limited SHM, ring_capacity should be bounded.
	hw := HWProfile{
		NICSpeedMbps: 10000,
		NICQueues:    4,
		CPUCores:     8,
		TotalRAMMB:   8192,
		ShmFreeMB:    256, // only 256 MB SHM
	}
	r := ComputeTuning(hw)
	totalShmMB := r.RingCapacity * r.RingSlotSize * r.Workers / (1024 * 1024)
	if totalShmMB > 256*7/10 {
		t.Errorf("ring_capacity %d causes SHM overflow: %d MB > %d MB available",
			r.RingCapacity, totalShmMB, hw.ShmFreeMB)
	}
	t.Logf("SHM-limited result: ring_capacity=%d, total SHM=%d MB", r.RingCapacity, totalShmMB)
}

func TestNextPow2(t *testing.T) {
	tests := [][2]int{{0, 1}, {1, 1}, {2, 2}, {3, 4}, {5, 8}, {1000, 1024}, {4096, 4096}, {4097, 8192}}
	for _, tt := range tests {
		got := nextPow2(tt[0])
		if got != tt[1] {
			t.Errorf("nextPow2(%d) = %d, want %d", tt[0], got, tt[1])
		}
	}
}

func TestPrevPow2(t *testing.T) {
	tests := [][2]int{{1, 1}, {2, 2}, {3, 2}, {5, 4}, {1000, 512}, {4096, 4096}, {4097, 4096}}
	for _, tt := range tests {
		got := prevPow2(tt[0])
		if got != tt[1] {
			t.Errorf("prevPow2(%d) = %d, want %d", tt[0], got, tt[1])
		}
	}
}
