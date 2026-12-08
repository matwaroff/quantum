package bench

import "slices"

type summary struct {
	Workflow       string   `json:"workflow"`
	Runs           int      `json:"runs"`
	Passed         int      `json:"passed"`
	TimedOut       int      `json:"timed_out"`
	TruePositives  int      `json:"true_positives"`
	FalsePositives int      `json:"false_positives"`
	FalseNegatives int      `json:"false_negatives"`
	CriticalMisses int      `json:"critical_misses"`
	PassRate       float64  `json:"pass_rate"`
	Recall         *float64 `json:"recall"`
	Precision      *float64 `json:"precision"`
}

type comparison struct {
	Baseline              string   `json:"baseline"`
	Pairs                 int      `json:"pairs"`
	SuccessfulPairs       int      `json:"successful_pairs"`
	TokenPairs            int      `json:"token_pairs"`
	MedianTokenSavings    *float64 `json:"median_token_savings"`
	MedianElapsedIncrease *float64 `json:"median_elapsed_increase"`
	PassRateDifferencePP  float64  `json:"pass_rate_difference_pp"`
	RecallDifferencePP    *float64 `json:"recall_difference_pp"`
	PrecisionDifferencePP *float64 `json:"precision_difference_pp"`
	CriticalRegressions   int      `json:"critical_regressions"`
}

func summarize(trials []trial, workflows []workflow, measureEfficiency bool) ([]summary, []comparison) {
	type pairKey struct {
		scenario   string
		repetition int
	}
	quantumTrials := make(map[pairKey]trial)
	groups := make(map[string][]trial)
	for _, trial := range trials {
		groups[trial.Workflow] = append(groups[trial.Workflow], trial)
		if trial.Workflow == "quantum" {
			quantumTrials[pairKey{trial.Scenario, trial.Repetition}] = trial
		}
	}

	var summaries []summary
	var quantumSummary summary
	for _, workflow := range workflows {
		result := score(groups[workflow.id])
		result.Workflow = workflow.id
		summaries = append(summaries, result)
		if workflow.id == "quantum" {
			quantumSummary = result
		}
	}
	var comparisons []comparison
	for _, baseline := range summaries {
		if baseline.Workflow == "quantum" {
			continue
		}
		result := comparison{
			Baseline: baseline.Workflow, PassRateDifferencePP: 100 * (quantumSummary.PassRate - baseline.PassRate),
			RecallDifferencePP:    difference(quantumSummary.Recall, baseline.Recall),
			PrecisionDifferencePP: difference(quantumSummary.Precision, baseline.Precision),
		}
		var tokens, elapsed []float64
		for _, control := range groups[baseline.Workflow] {
			treatment, ok := quantumTrials[pairKey{control.Scenario, control.Repetition}]
			if !ok {
				continue
			}
			result.Pairs++
			for _, check := range control.Checks {
				if check.Critical && check.Passed && !checkPassed(treatment.Checks, check.Path) {
					result.CriticalRegressions++
				}
			}
			if treatment.Status != "passed" || control.Status != "passed" {
				continue
			}
			result.SuccessfulPairs++
			if measureEfficiency {
				controlTokens, controlKnown := tokenTotal(control)
				treatmentTokens, treatmentKnown := tokenTotal(treatment)
				if controlKnown && treatmentKnown && controlTokens > 0 {
					tokens = append(tokens, (controlTokens-treatmentTokens)/controlTokens)
				}
				if duration := elapsedTotal(control); duration > 0 {
					elapsed = append(elapsed, (elapsedTotal(treatment)-duration)/duration)
				}
			}
		}
		result.TokenPairs = len(tokens)
		result.MedianTokenSavings = median(tokens)
		result.MedianElapsedIncrease = median(elapsed)
		comparisons = append(comparisons, result)
	}
	return summaries, comparisons
}

func score(trials []trial) summary {
	result := summary{Runs: len(trials)}
	for _, trial := range trials {
		switch trial.Status {
		case "passed":
			result.Passed++
		case "timeout":
			result.TimedOut++
		}
		flagged := make(map[string]bool)
		for _, finding := range trial.Review {
			if flagged[finding.ID] {
				continue
			}
			flagged[finding.ID] = true
			if slices.Contains(trial.Expected, finding.ID) {
				result.TruePositives++
			} else {
				result.FalsePositives++
			}
		}
		for _, id := range trial.Expected {
			if !flagged[id] {
				result.FalseNegatives++
				if slices.Contains(trial.Critical, id) {
					result.CriticalMisses++
				}
			}
		}
	}
	if rate := ratio(result.Passed, result.Runs); rate != nil {
		result.PassRate = *rate
	}
	result.Recall = ratio(result.TruePositives, result.TruePositives+result.FalseNegatives)
	result.Precision = ratio(result.TruePositives, result.TruePositives+result.FalsePositives)
	return result
}

func ratio(numerator, denominator int) *float64 {
	if denominator == 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}

func difference(treatment, control *float64) *float64 {
	if treatment == nil || control == nil {
		return nil
	}
	value := 100 * (*treatment - *control)
	return &value
}

func median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	value := (values[(len(values)-1)/2] + values[len(values)/2]) / 2
	return &value
}

func tokenTotal(trial trial) (float64, bool) {
	var total float64
	for _, phase := range trial.Phases {
		if phase.Tokens == nil {
			return 0, false
		}
		total += float64(*phase.Tokens)
	}
	return total, len(trial.Phases) == 3
}

func elapsedTotal(trial trial) float64 {
	var total float64
	for _, phase := range trial.Phases {
		total += phase.ElapsedMS
	}
	return total
}

func checkPassed(checks []checkResult, path string) bool {
	return slices.ContainsFunc(checks, func(check checkResult) bool { return check.Path == path && check.Passed })
}
