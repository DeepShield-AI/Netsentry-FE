package flowfeat

import (
	"math"
	"testing"
)

// ───── Welford tests ──────────────────────────────────────────────────────────

func TestWelford_Empty(t *testing.T) {
	var w Welford
	if w.Mean() != 0 {
		t.Errorf("empty mean = %f, want 0", w.Mean())
	}
	if w.Skewness() != 0 {
		t.Errorf("empty skewness = %f, want 0", w.Skewness())
	}
	if w.Kurtosis() != 0 {
		t.Errorf("empty kurtosis = %f, want 0", w.Kurtosis())
	}
}

func TestWelford_SingleValue(t *testing.T) {
	var w Welford
	w.Add(42)
	if w.Mean() != 42 {
		t.Errorf("single mean = %f, want 42", w.Mean())
	}
	if w.Min != 42 || w.Max != 42 {
		t.Errorf("single min/max = %f/%f, want 42/42", w.Min, w.Max)
	}
}

func TestWelford_KnownDistribution(t *testing.T) {
	var w Welford
	// Add values 1..100
	for i := 1; i <= 100; i++ {
		w.Add(float64(i))
	}
	if w.N != 100 {
		t.Fatalf("N = %d, want 100", w.N)
	}
	if w.Min != 1 || w.Max != 100 {
		t.Errorf("min/max = %f/%f, want 1/100", w.Min, w.Max)
	}
	// Mean of 1..100 = 50.5
	if math.Abs(w.Mean()-50.5) > 1e-10 {
		t.Errorf("mean = %f, want 50.5", w.Mean())
	}
	// Uniform distribution 1..100 has skewness ≈ 0
	if math.Abs(w.Skewness()) > 0.1 {
		t.Errorf("skewness = %f, want ≈0", w.Skewness())
	}
	// Uniform distribution excess kurtosis ≈ -1.2
	if math.Abs(w.Kurtosis()+1.2) > 0.1 {
		t.Errorf("kurtosis = %f, want ≈-1.2", w.Kurtosis())
	}
}

// ───── TDigest tests ──────────────────────────────────────────────────────────

func TestTDigest_Empty(t *testing.T) {
	td := NewTDigest(100)
	if td.Quantile(0.5) != 0 {
		t.Errorf("empty median = %f, want 0", td.Quantile(0.5))
	}
}

func TestTDigest_SingleValue(t *testing.T) {
	td := NewTDigest(100)
	td.Add(42)
	if td.Quantile(0.5) != 42 {
		t.Errorf("single median = %f, want 42", td.Quantile(0.5))
	}
}

func TestTDigest_Quantiles(t *testing.T) {
	td := NewTDigest(100)
	for i := 1; i <= 1000; i++ {
		td.Add(float64(i))
	}
	// Median should be ~500
	med := td.Quantile(0.5)
	if math.Abs(med-500) > 20 {
		t.Errorf("median = %f, want ≈500", med)
	}
	// Q1 should be ~250
	q1 := td.Quantile(0.25)
	if math.Abs(q1-250) > 20 {
		t.Errorf("Q1 = %f, want ≈250", q1)
	}
	// Q3 should be ~750
	q3 := td.Quantile(0.75)
	if math.Abs(q3-750) > 20 {
		t.Errorf("Q3 = %f, want ≈750", q3)
	}
}

// ───── FFT tests ──────────────────────────────────────────────────────────────

func TestFFT_Empty(t *testing.T) {
	result := FFTTopFeatures(nil, 10)
	if len(result) != 10 {
		t.Fatalf("len = %d, want 10", len(result))
	}
	for i, v := range result {
		if v != 0 {
			t.Errorf("result[%d] = %f, want 0", i, v)
		}
	}
}

func TestFFT_SineWave(t *testing.T) {
	// Generate a pure sine wave — FFT should produce a clear dominant frequency
	n := 256
	signal := make([]float64, n)
	freq := 10.0 // 10 cycles over the signal
	for i := 0; i < n; i++ {
		signal[i] = math.Sin(2 * math.Pi * freq * float64(i) / float64(n))
	}
	result := FFTTopFeatures(signal, 5)
	if len(result) != 5 {
		t.Fatalf("len = %d, want 5", len(result))
	}
	// Top feature should be non-zero (dominant frequency component)
	if result[0] == 0 {
		t.Error("top FFT feature is 0 for sine wave input")
	}
}

func TestNextPow2(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 1}, {1, 1}, {2, 2}, {3, 4}, {4, 4}, {5, 8}, {100, 128}, {256, 256}, {257, 512},
	}
	for _, tc := range cases {
		got := nextPow2(tc.in)
		if got != tc.want {
			t.Errorf("nextPow2(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
