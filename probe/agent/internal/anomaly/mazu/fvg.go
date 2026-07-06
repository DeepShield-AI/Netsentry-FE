package mazu

import (
	"math"
	"math/cmplx"
)

// ComputeDFTMatrix matches agent/FVG.py FeatureEngine.compute_dft_matrix (5×5, quantize [0,10]).
func ComputeDFTMatrix(sLen, sTime []uint32, sProto []uint8, sPay []uint16) [matrixRows][matrixCols]float32 {
	var arrSize [matrixCols]float32
	var arrTime [matrixCols]float32
	var arrProto [matrixCols]float32
	var arrPay [matrixCols]float32

	for i := 0; i < matrixCols; i++ {
		if i < len(sLen) {
			arrSize[i] = float32(sLen[i])
		}
		if i < len(sTime) {
			arrTime[i] = float32(sTime[i])
		}
		if i < len(sProto) {
			arrProto[i] = float32(sProto[i])
		}
		if i < len(sPay) {
			arrPay[i] = float32(sPay[i])
		}
	}

	if arrTime[0] != 0 {
		base := arrTime[0]
		for i := range arrTime {
			arrTime[i] -= base
		}
	}

	var jitter [matrixCols]float32
	jitter[0] = 0
	for i := 1; i < matrixCols; i++ {
		jitter[i] = arrTime[i] - arrTime[i-1]
	}

	h := [matrixRows][matrixCols]complex128{}
	for j := 0; j < matrixCols; j++ {
		h[0][j] = complex(float64(arrSize[j]), 0)
		h[1][j] = complex(float64(arrTime[j]), 0)
		h[2][j] = complex(float64(jitter[j]), 0)
		h[3][j] = complex(float64(arrProto[j]), 0)
		h[4][j] = complex(float64(arrPay[j]), 0)
	}

	f := fft2ShiftedMag(h)

	zMax := f[0][0]
	zMin := f[0][0]
	for r := 0; r < matrixRows; r++ {
		for c := 0; c < matrixCols; c++ {
			v := f[r][c]
			if v > zMax {
				zMax = v
			}
			if v < zMin {
				zMin = v
			}
		}
	}
	if zMax-zMin < 1e-9 {
		return [matrixRows][matrixCols]float32{}
	}

	scale := float64(cQuantMax-cQuantMin) / (zMax - zMin)
	var out [matrixRows][matrixCols]float32
	for r := 0; r < matrixRows; r++ {
		for c := 0; c < matrixCols; c++ {
			v := math.Floor(scale*(f[r][c]-zMin)) + float64(cQuantMin)
			if v < cQuantMin {
				v = cQuantMin
			}
			if v > cQuantMax {
				v = cQuantMax
			}
			out[r][c] = float32(v)
		}
	}
	return out
}

func fft2ShiftedMag(h [matrixRows][matrixCols]complex128) [matrixRows][matrixCols]float64 {
	work := h
	for c := 0; c < matrixCols; c++ {
		col := extractCol(work, c)
		ft := fft1D(col)
		putCol(&work, c, ft)
	}
	for r := 0; r < matrixRows; r++ {
		row := extractRow(work, r)
		ft := fft1D(row)
		putRow(&work, r, ft)
	}
	work = fftShift2D(work)

	var mag [matrixRows][matrixCols]float64
	for r := 0; r < matrixRows; r++ {
		for c := 0; c < matrixCols; c++ {
			mag[r][c] = cmplx.Abs(work[r][c])
		}
	}
	return mag
}

func extractRow(h [matrixRows][matrixCols]complex128, r int) []complex128 {
	out := make([]complex128, matrixCols)
	copy(out, h[r][:])
	return out
}

func extractCol(h [matrixRows][matrixCols]complex128, c int) []complex128 {
	out := make([]complex128, matrixRows)
	for r := 0; r < matrixRows; r++ {
		out[r] = h[r][c]
	}
	return out
}

func putRow(h *[matrixRows][matrixCols]complex128, r int, v []complex128) {
	for c := 0; c < matrixCols; c++ {
		h[r][c] = v[c]
	}
}

func putCol(h *[matrixRows][matrixCols]complex128, c int, v []complex128) {
	for r := 0; r < matrixRows; r++ {
		h[r][c] = v[r]
	}
}

func fftShift1D(in []complex128) []complex128 {
	n := len(in)
	mid := (n + 1) / 2
	out := make([]complex128, n)
	copy(out[0:n-mid], in[mid:n])
	copy(out[n-mid:n], in[0:mid])
	return out
}

func fftShift2D(h [matrixRows][matrixCols]complex128) [matrixRows][matrixCols]complex128 {
	var tmp [matrixRows][matrixCols]complex128
	for r := 0; r < matrixRows; r++ {
		row := extractRow(h, r)
		sh := fftShift1D(row)
		putRow(&tmp, r, sh)
	}
	var out [matrixRows][matrixCols]complex128
	for c := 0; c < matrixCols; c++ {
		col := extractCol(tmp, c)
		sh := fftShift1D(col)
		putCol(&out, c, sh)
	}
	return out
}

func fft1D(x []complex128) []complex128 {
	n := len(x)
	if n == 0 {
		return x
	}
	out := make([]complex128, n)
	for k := 0; k < n; k++ {
		var sum complex128
		for j := 0; j < n; j++ {
			angle := -2 * math.Pi * float64(k*j) / float64(n)
			sum += x[j] * cmplx.Exp(complex(0, angle))
		}
		out[k] = sum
	}
	return out
}
