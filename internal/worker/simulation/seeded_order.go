package simulation

import "math/rand"

// splitmix64 constants (Steele, Lea and Flood, "Fast splittable
// pseudorandom number generators"): they spread consecutive day offsets
// of one seed, and nearby seeds, over unrelated generator seeds.
const (
	splitmixIncrement = 0x9e3779b97f4a7c15
	splitmixMultiply1 = 0xbf58476d1ce4e5b9
	splitmixMultiply2 = 0x94d049bb133111eb
	splitmixShift1    = 30
	splitmixShift2    = 27
	splitmixShift3    = 31
)

// seededOrder shuffles ids in place from a seeded pool's seed and the
// day's offset in the window (0 = the window's first day). Pure: the same
// seed, day and ids give the same order on every run and replay, and the
// order needs no SideEffect.
func seededOrder(ids []int32, seed int64, day int) {
	rng := rand.New(rand.NewSource(int64(daySeed(seed, day))))
	rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
}

// daySeed mixes seed and day with splitmix64.
func daySeed(seed int64, day int) uint64 {
	z := uint64(seed) + uint64(day+1)*splitmixIncrement
	z = (z ^ (z >> splitmixShift1)) * splitmixMultiply1
	z = (z ^ (z >> splitmixShift2)) * splitmixMultiply2
	return z ^ (z >> splitmixShift3)
}
