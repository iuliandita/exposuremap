package review_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iuliandita/exposuremap/internal/benchmark"
	"github.com/iuliandita/exposuremap/internal/review"
)

func TestScorePassesAtExactThresholds(t *testing.T) {
	corpus, results, assessments := exactGateFixture()

	report, err := review.Score(corpus, results, assessments)
	if err != nil {
		t.Fatalf("Score() error = %v", err)
	}
	if !report.Passed || len(report.BlockingReasons) != 0 {
		t.Fatalf("Score() report = %#v, want passing", report)
	}
	assertRatio(t, "completeness", report.Completeness, 14, 20)
	assertRatio(t, "resolution", report.Resolution, 9, 10)
	assertRatio(t, "warning precision", report.WarningPrecision, 19, 20)
	assertRatio(t, "usefulness", report.UsefulnessAgreement, 8, 10)
}

func TestScoreRejectsDuplicateReviewerRole(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	assessments = append(assessments, assessments[0])

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "duplicate primary assessment") {
		t.Fatalf("Score() error = %v, want duplicate assessment", err)
	}
}

func TestScoreRequiresIndependentReviewerIdentities(t *testing.T) {
	for _, caseID := range []string{"case-01", "case-11"} {
		for _, test := range []struct {
			name      string
			reviewers map[review.Role]string
		}{
			{
				name:      "secondary is primary",
				reviewers: map[review.Role]string{review.RolePrimary: "one", review.RoleSecondary: "one"},
			},
			{
				name:      "adjudicator is primary",
				reviewers: map[review.Role]string{review.RolePrimary: "one", review.RoleSecondary: "two", review.RoleAdjudicator: "one"},
			},
			{
				name:      "adjudicator is secondary",
				reviewers: map[review.Role]string{review.RolePrimary: "one", review.RoleSecondary: "two", review.RoleAdjudicator: "two"},
			},
		} {
			t.Run(caseID+" "+test.name, func(t *testing.T) {
				corpus, results, assessments := exactGateFixture()
				template := assessments[0]
				template.CaseID = caseID
				if caseID != "case-01" {
					template.FindingReviews = nil
				}
				assessments = slices.DeleteFunc(assessments, func(assessment review.Assessment) bool {
					return assessment.CaseID == caseID
				})
				for role, reviewer := range test.reviewers {
					assessment := template
					assessment.Role, assessment.Reviewer = role, reviewer
					assessments = append(assessments, assessment)
				}

				_, err := review.Score(corpus, results, assessments)
				if err == nil || !strings.Contains(err.Error(), caseID+" requires independent reviewers") {
					t.Fatalf("Score() error = %v, want reviewer independence error", err)
				}
			})
		}
	}
}

func TestScoreRequiresAdjudicationWithoutFindings(t *testing.T) {
	tests := []struct {
		name            string
		proposedFailure bool
		unreviewed      bool
		change          func(*review.Assessment)
		wantError       bool
	}{
		{name: "agreement", change: func(*review.Assessment) {}},
		{name: "proposed failure", proposedFailure: true, change: func(*review.Assessment) {}, wantError: true},
		{name: "unreviewed proposed failure", proposedFailure: true, unreviewed: true, wantError: true},
		{name: "correctness", change: func(a *review.Assessment) { a.FactuallyCorrect = false }, wantError: true},
		{name: "severity", change: func(a *review.Assessment) { a.SeverityJustified = false }, wantError: true},
		{name: "usefulness", change: func(a *review.Assessment) { a.UsefulBeyondRawDiff = false }, wantError: true},
		{name: "unsupported claims", change: func(a *review.Assessment) { a.UnsupportedClaims = []string{"claim"} }, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			corpus, results, assessments := exactGateFixture()
			results[10].ProposedFailure = test.proposedFailure
			primary, secondary := assessments[0], assessments[1]
			primary.CaseID, secondary.CaseID = "case-11", "case-11"
			primary.FindingReviews, secondary.FindingReviews = nil, nil
			if !test.unreviewed {
				test.change(&secondary)
				assessments = append(assessments, primary, secondary)
			}

			_, err := review.Score(corpus, results, assessments)
			if !test.wantError {
				if err != nil {
					t.Fatalf("Score() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "case-11 requires adjudication") {
				t.Fatalf("Score() error = %v, want adjudication requirement", err)
			}

			adjudicator := primary
			adjudicator.Role, adjudicator.Reviewer = review.RoleAdjudicator, "owner"
			if _, err := review.Score(corpus, results, append(assessments, adjudicator)); err != nil {
				t.Fatalf("Score() with adjudicator error = %v", err)
			}
		})
	}
}

func TestScoreRequiresEngineAndRulePackVersions(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	results[0].EngineVersion = ""
	results[1].RulePackVersion = ""

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "engine and rule-pack versions") {
		t.Fatalf("Score() error = %v, want version requirement", err)
	}
}

func TestScoreRequiresAdjudicationOnDisagreement(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	for index := range assessments {
		if assessments[index].CaseID == "case-01" && assessments[index].Role == review.RoleSecondary {
			assessments[index].UsefulBeyondRawDiff = false
		}
	}

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "case-01 requires adjudication") {
		t.Fatalf("Score() error = %v, want adjudication requirement", err)
	}
}

func TestScoreRequiresAdjudicationOnUnsupportedClaimDisagreement(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	for index := range assessments {
		if assessments[index].CaseID == "case-01" && assessments[index].Role == review.RoleSecondary {
			assessments[index].UnsupportedClaims = []string{"claims Internet reachability without context"}
		}
	}

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "case-01 requires adjudication") {
		t.Fatalf("Score() error = %v, want unsupported-claim adjudication", err)
	}
}

func TestScoreCountsAdjudicatedFalseFailure(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	results[0].Findings[0].Level = review.LevelFailure
	results[0].ProposedFailure = true
	assessments = append(assessments, review.Assessment{
		SchemaVersion:       1,
		CaseID:              "case-01",
		Reviewer:            "owner",
		Role:                review.RoleAdjudicator,
		FactuallyCorrect:    false,
		SeverityJustified:   false,
		UsefulBeyondRawDiff: true,
		FindingReviews: []review.FindingReview{
			{FindingID: "case-01-warning-1", Correct: false, SeverityJustified: false},
			{FindingID: "case-01-warning-2", Correct: true, SeverityJustified: true},
		},
	})

	report, err := review.Score(corpus, results, assessments)
	if err != nil {
		t.Fatalf("Score() error = %v", err)
	}
	if report.FalseFailures != 1 || report.Passed || !containsReason(report.BlockingReasons, "false CI failure") {
		t.Fatalf("Score() report = %#v, want one blocking false failure", report)
	}
}

func TestScoreRequiresAdjudicationForSampledCaseWithoutFindings(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	assessments = slices.DeleteFunc(assessments, func(assessment review.Assessment) bool {
		return assessment.CaseID == "case-20" && assessment.Role == review.RoleAdjudicator
	})

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "case-20 requires adjudication") {
		t.Fatalf("Score() error = %v, want sampled-case adjudication requirement", err)
	}
}

func TestScoreAllowsOnlyAdjudicatorForSampledCaseWithoutFindings(t *testing.T) {
	corpus, results, assessments := exactGateFixture()

	report, err := review.Score(corpus, results, assessments)
	if err != nil {
		t.Fatalf("Score() error = %v", err)
	}
	if !report.Passed || report.MissedChanges != 0 {
		t.Fatalf("Score() report = %#v, want passing with no missed changes", report)
	}
	assertRatio(t, "warning precision", report.WarningPrecision, 19, 20)
	assertRatio(t, "usefulness", report.UsefulnessAgreement, 8, 10)
}

func TestScoreMissedChanges(t *testing.T) {
	tests := []struct {
		name              string
		caseID            string
		primaryMissed     bool
		secondaryMissed   bool
		omitSecondary     bool
		withAdjudicator   bool
		adjudicatorMissed bool
		wantMisses        int
		wantAdjudication  bool
	}{
		{
			name: "agreed miss with findings", caseID: "case-01",
			primaryMissed: true, secondaryMissed: true, wantMisses: 1,
		},
		{
			name: "agreed miss without findings", caseID: "case-11",
			primaryMissed: true, secondaryMissed: true, wantMisses: 1,
		},
		{
			name: "split reviews without findings", caseID: "case-11",
			secondaryMissed: true, wantAdjudication: true,
		},
		{
			name: "lone miss without findings", caseID: "case-11",
			primaryMissed: true, omitSecondary: true, wantAdjudication: true,
		},
		{
			name: "adjudicator clears agreed miss with findings", caseID: "case-01",
			primaryMissed: true, secondaryMissed: true, withAdjudicator: true,
		},
		{
			name: "adjudicator clears agreed miss without findings", caseID: "case-11",
			primaryMissed: true, secondaryMissed: true, withAdjudicator: true,
		},
		{
			name: "adjudicator confirms split reviews without findings", caseID: "case-11",
			primaryMissed: true, withAdjudicator: true, adjudicatorMissed: true, wantMisses: 1,
		},
		{
			name: "adjudicator alone marks sampled case without findings", caseID: "case-20",
			withAdjudicator: true, adjudicatorMissed: true, wantMisses: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			corpus, results, assessments := exactGateFixture()
			primary, secondary := assessments[0], assessments[1]
			primary.CaseID, secondary.CaseID = test.caseID, test.caseID
			primary.MissedChange, secondary.MissedChange = test.primaryMissed, test.secondaryMissed
			if test.caseID != "case-01" {
				primary.FindingReviews, secondary.FindingReviews = nil, nil
			}
			assessments = slices.DeleteFunc(assessments, func(assessment review.Assessment) bool {
				return assessment.CaseID == test.caseID
			})
			if test.caseID != "case-20" {
				assessments = append(assessments, primary)
				if !test.omitSecondary {
					assessments = append(assessments, secondary)
				}
			}
			if test.withAdjudicator {
				adjudicator := primary
				adjudicator.Role, adjudicator.Reviewer = review.RoleAdjudicator, "owner"
				adjudicator.MissedChange = test.adjudicatorMissed
				assessments = append(assessments, adjudicator)
			}

			report, err := review.Score(corpus, results, assessments)
			if test.wantAdjudication {
				if err == nil || !strings.Contains(err.Error(), test.caseID+" requires adjudication") {
					t.Fatalf("Score() error = %v, want adjudication requirement", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Score() error = %v", err)
			}
			if report.MissedChanges != test.wantMisses || report.Passed != (test.wantMisses == 0) ||
				containsReason(report.BlockingReasons, "meaningful changes were missed") != (test.wantMisses > 0) {
				t.Fatalf("Score() report = %#v, want %d blocking missed changes", report, test.wantMisses)
			}
		})
	}
}

func TestScoreBlocksSuppliedNonsampledAdjudicatorMiss(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	assessments = append(assessments, review.Assessment{
		SchemaVersion: 1,
		CaseID:        "case-11",
		Reviewer:      "owner",
		Role:          review.RoleAdjudicator,
		MissedChange:  true,
	})

	report, err := review.Score(corpus, results, assessments)
	if err != nil {
		t.Fatalf("Score() error = %v", err)
	}
	if report.MissedChanges != 1 || report.Passed {
		t.Fatalf("Score() report = %#v, want supplied miss to block", report)
	}
}

func TestScoreStillRequiresPrimaryAndSecondaryForFindingCase(t *testing.T) {
	corpus, results, assessments := exactGateFixture()
	assessments = slices.DeleteFunc(assessments, func(assessment review.Assessment) bool {
		return assessment.CaseID == "case-01" && assessment.Role == review.RoleSecondary
	})
	assessments = append(assessments, review.Assessment{
		SchemaVersion: 1,
		CaseID:        "case-01",
		Reviewer:      "owner",
		Role:          review.RoleAdjudicator,
		FindingReviews: []review.FindingReview{
			{FindingID: "case-01-warning-1", Correct: true, SeverityJustified: true},
			{FindingID: "case-01-warning-2", Correct: true, SeverityJustified: true},
		},
	})

	_, err := review.Score(corpus, results, assessments)
	if err == nil || !strings.Contains(err.Error(), "case-01 requires primary and secondary assessments") {
		t.Fatalf("Score() error = %v, want primary/secondary requirement", err)
	}
}

func TestScoreBlocksValuesBelowThresholds(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func([]review.Result, []review.Assessment)
		wantReason string
	}{
		{
			name: "completeness",
			mutate: func(results []review.Result, _ []review.Assessment) {
				results[13].Status = review.StatusIncomplete
			},
			wantReason: "completeness",
		},
		{
			name: "resolution",
			mutate: func(results []review.Result, _ []review.Assessment) {
				results[0].ResolvedElements = 8
			},
			wantReason: "resolved elements",
		},
		{
			name: "precision",
			mutate: func(_ []review.Result, assessments []review.Assessment) {
				for index := range assessments {
					if assessments[index].CaseID == "case-09" {
						assessments[index].FindingReviews[1].Correct = false
						assessments[index].FactuallyCorrect = false
					}
				}
			},
			wantReason: "warning precision",
		},
		{
			name: "usefulness",
			mutate: func(_ []review.Result, assessments []review.Assessment) {
				for index := range assessments {
					if assessments[index].CaseID == "case-08" {
						assessments[index].UsefulBeyondRawDiff = false
					}
				}
			},
			wantReason: "usefulness",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			corpus, results, assessments := exactGateFixture()
			test.mutate(results, assessments)

			report, err := review.Score(corpus, results, assessments)
			if err != nil {
				t.Fatalf("Score() error = %v", err)
			}
			if report.Passed || !containsReason(report.BlockingReasons, test.wantReason) {
				t.Fatalf("Score() report = %#v, want blocking reason containing %q", report, test.wantReason)
			}
		})
	}
}

func exactGateFixture() (benchmark.Corpus, []review.Result, []review.Assessment) {
	corpus := benchmark.Corpus{SchemaVersion: 1}
	results := make([]review.Result, 0, 20)
	assessments := make([]review.Assessment, 0, 20)
	for index := 0; index < 20; index++ {
		caseID := fmt.Sprintf("case-%02d", index+1)
		corpus.Cases = append(corpus.Cases, benchmark.Case{
			ID:          caseID,
			Repository:  fmt.Sprintf("https://github.com/example/repo-%02d", index+1),
			LicenseURL:  fmt.Sprintf("https://github.com/example/repo-%02d/blob/main/LICENSE", index+1),
			LicenseSPDX: "MIT",
			PullRequest: index + 1,
			MergedAt:    time.Date(2026, 7, index+1, 0, 0, 0, 0, time.UTC),
			BaseSHA:     strings.Repeat("a", 39) + string(rune('a'+index%6)),
			HeadSHA:     strings.Repeat("b", 39) + string(rune('a'+index%6)),
			Kind:        benchmark.CaseReal,
			Split:       benchmark.SplitTraining,
			Paths:       []string{"compose.yaml"},
		})

		result := review.Result{
			CaseID:          caseID,
			Status:          review.StatusIncomplete,
			EngineVersion:   "v0.1.0-test",
			RulePackVersion: "v0.1.0-test",
			SampledForHuman: (index+1)%10 == 0,
		}
		if index < 14 {
			result.Status = review.StatusComplete
		}
		if index == 0 {
			result.ObservedElements = 10
			result.ResolvedElements = 9
		}
		if index < 10 {
			result.Findings = []review.Finding{
				{ID: caseID + "-warning-1", RuleID: "EXPOSURE001", Level: review.LevelWarning},
				{ID: caseID + "-warning-2", RuleID: "EXPOSURE002", Level: review.LevelWarning},
			}
			correctSecond := index != 9
			for _, reviewer := range []struct {
				name string
				role review.Role
			}{
				{name: "reviewer-primary", role: review.RolePrimary},
				{name: "reviewer-secondary", role: review.RoleSecondary},
			} {
				assessments = append(assessments, review.Assessment{
					SchemaVersion:       1,
					CaseID:              caseID,
					Reviewer:            reviewer.name,
					Role:                reviewer.role,
					FactuallyCorrect:    correctSecond,
					SeverityJustified:   true,
					UsefulBeyondRawDiff: index < 8,
					FindingReviews: []review.FindingReview{
						{FindingID: caseID + "-warning-1", Correct: true, SeverityJustified: true},
						{FindingID: caseID + "-warning-2", Correct: correctSecond, SeverityJustified: true},
					},
				})
			}
		}
		if result.SampledForHuman {
			assessment := review.Assessment{
				SchemaVersion:       1,
				CaseID:              caseID,
				Reviewer:            "owner",
				Role:                review.RoleAdjudicator,
				FactuallyCorrect:    true,
				SeverityJustified:   true,
				UsefulBeyondRawDiff: index < 8,
			}
			for _, finding := range result.Findings {
				correct := !strings.HasSuffix(finding.ID, "warning-2") || index != 9
				assessment.FindingReviews = append(assessment.FindingReviews, review.FindingReview{
					FindingID:         finding.ID,
					Correct:           correct,
					SeverityJustified: true,
				})
			}
			assessments = append(assessments, assessment)
		}
		results = append(results, result)
	}
	return corpus, results, assessments
}

func assertRatio(t *testing.T, name string, got review.Ratio, numerator, denominator int) {
	t.Helper()
	if got.Numerator != numerator || got.Denominator != denominator {
		t.Fatalf("%s = %#v, want %d/%d", name, got, numerator, denominator)
	}
}

func containsReason(reasons []string, part string) bool {
	for _, reason := range reasons {
		if strings.Contains(reason, part) {
			return true
		}
	}
	return false
}
