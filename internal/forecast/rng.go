package forecast

import (
	"math"
	"math/rand/v2"
)

// poissonInversionLimit is the mean up to which poisson samples by
// sequential inversion; above it, by Hörmann's PTRS transformed rejection.
const poissonInversionLimit = 10

// sampler draws the distributions the forecast needs from one seeded PCG
// stream, so a forecast is reproducible from its seed.
type sampler struct {
	r *rand.Rand
}

// newSampler returns the stream of draw d under seed: draws are independent
// streams, so one draw's output does not depend on how many draws run.
func newSampler(seed uint64, stream uint64) sampler {
	return sampler{r: rand.New(rand.NewPCG(seed, stream))}
}

func (s sampler) uniform() float64 { return s.r.Float64() }

func (s sampler) bernoulli(p float64) bool { return s.r.Float64() < p }

// gamma draws Gamma(shape, 1) by Marsaglia and Tsang, boosting a shape
// below one.
func (s sampler) gamma(shape float64) float64 {
	if shape <= 0 {
		return 0
	}
	if shape < 1 {
		u := s.r.Float64()
		for u == 0 {
			u = s.r.Float64()
		}
		return s.gamma(shape+1) * math.Pow(u, 1/shape)
	}
	d := shape - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := s.r.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := s.r.Float64()
		if u < 1-0.0331*x*x*x*x || math.Log(u) < 0.5*x*x+d*(1-v+math.Log(v)) {
			return d * v
		}
	}
}

// meanOneGamma draws a gamma factor of mean one and the given shape, or one
// when shape is zero (the factor turned off).
func (s sampler) meanOneGamma(shape float64) float64 {
	if shape == 0 {
		return 1
	}
	return s.gamma(shape) / shape
}

// gammaRate draws Gamma(shape, rate).
func (s sampler) gammaRate(shape, rate float64) float64 {
	return s.gamma(shape) / rate
}

// beta draws Beta(a, b) as a ratio of gammas.
func (s sampler) beta(a, b float64) float64 {
	x := s.gamma(a)
	y := s.gamma(b)
	if x+y == 0 {
		if a+b <= 0 {
			return neutralFaceoffWinRate
		}
		return a / (a + b)
	}
	return x / (x + y)
}

// binomial draws Binomial(n, p) as a sum of Bernoulli trials, linear in n:
// n is a game's shots or a window's club games, starts or shots against,
// at most a few thousand.
func (s sampler) binomial(n int, p float64) int {
	k := 0
	for range n {
		if s.r.Float64() < p {
			k++
		}
	}
	return k
}

// poisson draws Poisson(mean).
func (s sampler) poisson(mean float64) int {
	switch {
	case mean <= 0 || math.IsNaN(mean):
		return 0
	case mean < poissonInversionLimit:
		return s.poissonInversion(mean)
	default:
		return s.poissonPTRS(mean)
	}
}

func (s sampler) poissonInversion(mean float64) int {
	p := math.Exp(-mean)
	cumulative := p
	u := s.r.Float64()
	k := 0
	for u > cumulative {
		k++
		p *= mean / float64(k)
		cumulative += p
		if p == 0 {
			break
		}
	}
	return k
}

// poissonPTRS is Hörmann's (1993) transformed rejection with squeeze.
func (s sampler) poissonPTRS(mean float64) int {
	slam := math.Sqrt(mean)
	loglam := math.Log(mean)
	b := 0.931 + 2.53*slam
	a := -0.059 + 0.02483*b
	invalpha := 1.1239 + 1.1328/(b-3.4)
	vr := 0.9277 - 3.6224/(b-2)
	for {
		u := s.r.Float64() - 0.5
		v := s.r.Float64()
		us := 0.5 - math.Abs(u)
		k := math.Floor((2*a/us+b)*u + mean + 0.43)
		if us >= 0.07 && v <= vr {
			return int(k)
		}
		if k < 0 || (us < 0.013 && v > us) {
			continue
		}
		lg, _ := math.Lgamma(k + 1)
		if math.Log(v)+math.Log(invalpha)-math.Log(a/(us*us)+b) <= -mean+k*loglam-lg {
			return int(k)
		}
	}
}
