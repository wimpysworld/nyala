package palette

import (
	"image/color"
	"runtime"
	"sync"
)

// BuildLUT fills lut with the nearest palette register for every RGB555 key,
// reusing the given slice when it is exactly the right size. It returns the
// table it wrote. Each entry is base plus the position of the nearest palette
// colour, so the table holds absolute terminal register numbers and its
// consumer adds nothing; base+len(palette) must not exceed 256. The build fans
// across WorkerCount goroutines; the split changes the work per goroutine,
// never the result.
func BuildLUT(lut []uint8, palette color.Palette, base int) []uint8 {
	lut, _ = buildLUT(lut, palette, base)
	return lut
}

// buildLUT has the same allocation and output behaviour as BuildLUT. It also
// reports whether the complete overwritten table equals the input table.
func buildLUT(lut []uint8, palette color.Palette, base int) ([]uint8, bool) {
	n := len(palette)
	var pr, pg, pb [256]int32
	for i, colour := range palette {
		r, g, b, _ := colour.RGBA()
		pr[i], pg[i], pb[i] = int32(r>>8), int32(g>>8), int32(b>>8)
	}
	equal := len(lut) == 1<<15 && cap(lut) == 1<<15
	if !equal {
		lut = make([]uint8, 1<<15)
	}
	if n == 0 {
		register := uint8(base) //nolint:gosec // base is bounded by 256
		for i := range lut {
			if equal && lut[i] != register {
				equal = false
			}
			lut[i] = register
		}
		return lut, equal
	}
	compare := equal
	workers := WorkerCount()
	var workerEqual [4]bool
	var wg sync.WaitGroup
	// Split along the 32 red levels so each worker processes whole (r, g) rows
	// and can reuse dr2 and rg2 across all 32 blue entries.
	for worker := range workers {
		rLo, rHi := 32*worker/workers, 32*(worker+1)/workers
		wg.Go(func() {
			equal := true
			var dr2, rg, cIdx, cRG, cPB [256]int32
			for rIdx := rLo; rIdx < rHi; rIdx++ {
				r := int32(rIdx<<3 | 4) //nolint:gosec // 5-bit channel centre in 4..252
				for j := range n {
					d := r - pr[j]
					dr2[j] = d * d
				}
				for gIdx := range 32 {
					g := int32(gIdx<<3 | 4) //nolint:gosec // 5-bit channel centre in 4..252
					// Compute squared RG distance once for all 32 blue levels and
					// track the exact nearest entry at four blue anchors so we can
					// prune entries that can never win at any b in [4..252].
					const (
						bA0 = 36
						bA1 = 100
						bA2 = 164
						bA3 = 228
					)
					bestD0, bestD1, bestD2, bestD3 := int32(1<<31-1), int32(1<<31-1), int32(1<<31-1), int32(1<<31-1)
					var w0, w1, w2, w3 int
					for j := range n {
						dg := g - pg[j]
						rgj := dr2[j] + dg*dg
						rg[j] = rgj
						pbj := pb[j]
						d0 := rgj + (bA0-pbj)*(bA0-pbj)
						if d0 < bestD0 {
							bestD0, w0 = d0, j
						}
						d1 := rgj + (bA1-pbj)*(bA1-pbj)
						if d1 < bestD1 {
							bestD1, w1 = d1, j
						}
						d2 := rgj + (bA2-pbj)*(bA2-pbj)
						if d2 < bestD2 {
							bestD2, w2 = d2, j
						}
						d3 := rgj + (bA3-pbj)*(bA3-pbj)
						if d3 < bestD3 {
							bestD3, w3 = d3, j
						}
					}
					maxUB := max(
						max(intervalUpperBound(rg[w0], pb[w0], 4, 68), intervalUpperBound(rg[w1], pb[w1], 68, 132)),
						max(intervalUpperBound(rg[w2], pb[w2], 132, 196), intervalUpperBound(rg[w3], pb[w3], 196, 252)),
					)
					cand := 0
					for j := range n {
						if rg[j] <= maxUB {
							cIdx[cand] = int32(j) //nolint:gosec // n <= 256
							cRG[cand] = rg[j]
							cPB[cand] = pb[j]
							cand++
						}
					}
					rowBase := rIdx<<10 | gIdx<<5
					for bIdx := range 32 {
						b := int32(bIdx<<3 | 4) //nolint:gosec // 5-bit channel centre in 4..252
						best, bestDistance := int32(0), int32(1<<31-1)
						for k := range cand {
							db := b - cPB[k]
							if distance := cRG[k] + db*db; distance < bestDistance {
								best, bestDistance = cIdx[k], distance
							}
						}
						register := uint8(base + int(best)) //nolint:gosec // base+len(palette) is bounded by 256.
						idx := rowBase | bIdx
						if compare && lut[idx] != register {
							equal = false
						}
						lut[idx] = register
					}
				}
			}
			workerEqual[worker] = equal
		})
	}
	wg.Wait()
	for worker := range workers {
		equal = equal && workerEqual[worker]
	}
	return lut, equal
}

// intervalUpperBound returns an exact upper bound on the squared RGB distance
// from palette entry (rgDist, pbVal) to any blue value in [lo, hi].
func intervalUpperBound(rgDist, pbVal, lo, hi int32) int32 {
	dLo := lo - pbVal
	if dLo < 0 {
		dLo = -dLo
	}
	dHi := hi - pbVal
	if dHi < 0 {
		dHi = -dHi
	}
	d := max(dLo, dHi)
	return rgDist + d*d
}

// WorkerCount returns the shared goroutine budget for palette and backend
// parallelism: at most four, and never more than GOMAXPROCS.
func WorkerCount() int { return min(4, runtime.GOMAXPROCS(0)) }
