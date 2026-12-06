package simreport

// Build computes the report of one batch from its Input.
func Build(in Input) (Report, error) {
	d := indexPools(in)
	results, acc, err := collectResults(in, d)
	if err != nil {
		return Report{}, err
	}
	variants := variantNames(in)
	arms := armNames(in)
	rep := Report{
		Version:     ReportVersion,
		Batch:       batchSummary(in, results),
		Runs:        acc,
		Outcomes:    outcomes(results, variants, arms),
		Contrasts:   armContrasts(results, variants, arms),
		Ablations:   ablations(results, in.Spec.Variants, arms),
		Costs:       costs(in, results, variants, arms),
		Tools:       toolUsage(in, results, variants, arms),
		Leakage:     leakage(in, results),
		Protocol:    protocol(in),
		Assumptions: assumptions(),
	}
	return rep, nil
}

func variantNames(in Input) []string {
	out := make([]string, len(in.Spec.Variants))
	for i, v := range in.Spec.Variants {
		out[i] = v.Name
	}
	return out
}

func armNames(in Input) []string {
	out := make([]string, len(in.Spec.Arms))
	for i, a := range in.Spec.Arms {
		out[i] = a.Name
	}
	return out
}

func batchSummary(in Input, results []result) BatchSummary {
	b := in.Batch
	s := BatchSummary{
		ID: b.ID, Name: b.Name, Status: b.Status, SpecHash: b.SpecHash,
		SpecVersion: b.SpecVersion, BuildVersion: b.BuildVersion, CreatedAt: b.CreatedAt,
	}
	if len(in.Spec.Arms) > 0 {
		s.ReferenceArm = in.Spec.Arms[0].Name
	}
	if len(in.Spec.Variants) > 0 {
		s.ReferenceVariant = in.Spec.Variants[0].Name
	}
	builds := map[string]struct{}{}
	for _, r := range results {
		builds[r.attempt.BuildVersion] = struct{}{}
	}
	s.ResultBuilds = sortedKeys(builds)
	return s
}
