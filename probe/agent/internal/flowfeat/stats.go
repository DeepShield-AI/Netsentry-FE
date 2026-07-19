// stats.go — streaming statistics primitives for online flow feature extraction.
//
// Provides:
//   - Welford: online mean, variance, skewness, kurtosis (single-pass, O(1) memory)
//   - TDigest: streaming quantile estimator (median, Q1, Q3) with bounded memory
//   - FFT: Radix-2 Cooley-Tukey FFT for IAT frequency feature extraction

package flowfeat

import (
	"math"
	"math/cmplx"
	"sort"
)

// ───── Welford online statistics ──────────────────────────────────────────────

// Welford computes mean, variance, skewness, and kurtosis in a single online
// pass using Welford's method extended to higher-order central moments.
// All updates are O(1) time and memory.
type Welford struct {
	N          uint64  // sample count
	Min        float64 // running min
	Max        float64 // running max
	mean       float64
	m2, m3, m4 float64 // 2nd, 3rd, 4th central moments
}

// Add adds a single observation.
func (w *Welford) Add(x float64) {
	if w.N == 0 {
		w.Min = x
		w.Max = x
	} else {
		if x < w.Min {
			w.Min = x
		}
		if x > w.Max {
			w.Max = x
		}
	}
	w.N++
	n := float64(w.N)
	delta := x - w.mean
	deltaN := delta / n
	deltaN2 := deltaN * deltaN
	term1 := delta * deltaN * (n - 1)

	w.m4 += term1*deltaN2*(n*n-3*n+3) + 6*deltaN2*w.m2 - 4*deltaN*w.m3
	w.m3 += term1*deltaN*(n-2) - 3*deltaN*w.m2
	w.m2 += term1
	w.mean += deltaN
}

// Mean returns the running mean.
func (w *Welford) Mean() float64 {
	if w.N == 0 {
		return 0
	}
	return w.mean
}

// Skewness returns Fisher's skewness (third standardized moment).
func (w *Welford) Skewness() float64 {
	if w.N < 3 || w.m2 == 0 {
		return 0
	}
	n := float64(w.N)
	return (math.Sqrt(n) * w.m3) / math.Pow(w.m2, 1.5)
}

// Kurtosis returns excess kurtosis (fourth standardized moment − 3).
func (w *Welford) Kurtosis() float64 {
	if w.N < 4 || w.m2 == 0 {
		return 0
	}
	n := float64(w.N)
	return (n*w.m4)/(w.m2*w.m2) - 3
}

// ───── Streaming t-digest (simplified) ────────────────────────────────────────

// TDigest is a simplified streaming quantile estimator. It keeps up to
// maxCentroids weighted centroids and merges when full. Provides ~1%
// accuracy at the median and ~0.1% at extremes.
type TDigest struct {
	centroids   []centroid
	unmerged    []float64
	totalCount  float64
	mergeThresh int
}

type centroid struct {
	mean  float64
	count float64
}

// NewTDigest creates a t-digest with up to `compression` centroids.
// compression=100 gives good accuracy with ~1.6 KB memory.
func NewTDigest(compression int) *TDigest {
	if compression < 20 {
		compression = 20
	}
	return &TDigest{
		centroids:   make([]centroid, 0, compression),
		unmerged:    make([]float64, 0, compression),
		mergeThresh: compression,
	}
}

// Add adds a single observation.
func (td *TDigest) Add(x float64) {
	td.unmerged = append(td.unmerged, x)
	if len(td.unmerged) >= td.mergeThresh {
		td.merge()
	}
}

func (td *TDigest) merge() {
	// Merge unmerged values into centroids.
	for _, x := range td.unmerged {
		td.centroids = append(td.centroids, centroid{mean: x, count: 1})
		td.totalCount++
	}
	td.unmerged = td.unmerged[:0]

	// Sort by mean.
	sort.Slice(td.centroids, func(i, j int) bool {
		return td.centroids[i].mean < td.centroids[j].mean
	})

	// Compress: merge adjacent centroids that are close together.
	if len(td.centroids) <= td.mergeThresh {
		return
	}
	merged := make([]centroid, 0, td.mergeThresh)
	merged = append(merged, td.centroids[0])
	for i := 1; i < len(td.centroids); i++ {
		last := &merged[len(merged)-1]
		// Simple merge rule: merge if combined count is small relative to total.
		combinedCount := last.count + td.centroids[i].count
		qLast := (last.count / 2) / td.totalCount
		maxSize := 4 * td.totalCount * qLast * (1 - qLast) / float64(td.mergeThresh)
		if maxSize < 1 {
			maxSize = 1
		}
		if combinedCount <= maxSize {
			// Merge into last.
			last.mean = (last.mean*last.count + td.centroids[i].mean*td.centroids[i].count) / combinedCount
			last.count = combinedCount
		} else {
			merged = append(merged, td.centroids[i])
		}
	}
	td.centroids = merged
}

// Quantile returns the estimated value at quantile q ∈ [0,1].
func (td *TDigest) Quantile(q float64) float64 {
	if len(td.unmerged) > 0 {
		td.merge()
	}
	if len(td.centroids) == 0 {
		return 0
	}
	if len(td.centroids) == 1 {
		return td.centroids[0].mean
	}

	target := q * td.totalCount
	cumulative := 0.0
	for i, c := range td.centroids {
		if cumulative+c.count > target {
			// Interpolate within this centroid.
			if i == 0 {
				return c.mean
			}
			prev := td.centroids[i-1]
			innerQ := (target - cumulative) / c.count
			return prev.mean + (c.mean-prev.mean)*innerQ
		}
		cumulative += c.count
	}
	return td.centroids[len(td.centroids)-1].mean
}

// ───── FFT (Radix-2 Cooley-Tukey) ────────────────────────────────────────────

// FFTTopFeatures computes the FFT of the input signal (IAT values), ranks
// frequency components by magnitude, and returns the top-N features as
// arctan(frequency) values — matching lzprobe's output format.
func FFTTopFeatures(signal []float64, topN int) []float64 {
	if len(signal) == 0 || topN <= 0 {
		return make([]float64, topN)
	}

	// Pad to next power of 2.
	n := nextPow2(len(signal))
	padded := make([]complex128, n)
	for i, v := range signal {
		padded[i] = complex(v, 0)
	}

	// In-place FFT.
	fft(padded)

	// Compute magnitudes for positive frequencies only (n/2).
	type freqMag struct {
		freq float64
		mag  float64
	}
	halfN := n / 2
	if halfN == 0 {
		halfN = 1
	}
	freqs := make([]freqMag, halfN)
	for i := 0; i < halfN; i++ {
		freqs[i] = freqMag{
			freq: float64(i) / float64(n),
			mag:  cmplx.Abs(padded[i]),
		}
	}

	// Sort by magnitude descending.
	sort.Slice(freqs, func(i, j int) bool {
		return freqs[i].mag > freqs[j].mag
	})

	// Take top-N arctan(freq) features.
	result := make([]float64, topN)
	for i := 0; i < topN && i < len(freqs); i++ {
		result[i] = math.Atan(freqs[i].freq)
	}
	return result
}

// fft performs an in-place radix-2 Cooley-Tukey FFT.
func fft(a []complex128) {
	n := len(a)
	if n <= 1 {
		return
	}

	// Bit-reversal permutation.
	j := 0
	for i := 1; i < n; i++ {
		bit := n >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}

	// Butterfly operations.
	for size := 2; size <= n; size *= 2 {
		halfSize := size / 2
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wn := complex(1, 0)
			for k := 0; k < halfSize; k++ {
				u := a[start+k]
				v := wn * a[start+k+halfSize]
				a[start+k] = u + v
				a[start+k+halfSize] = u - v
				wn *= w
			}
		}
	}
}

func nextPow2(n int) int {
	if n <= 1 {
		return 1
	}
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}
