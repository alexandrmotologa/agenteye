package healer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/audit"
	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/synthesizer"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

// TestFailure describes one intercepted Playwright failure extracted from test execution.
type TestFailure struct {
	TestFile      string `json:"test_file"`
	Line          int    `json:"line"`
	TestTitle     string `json:"test_title"`
	FailedLocator string `json:"failed_locator"`
	ErrorMessage  string `json:"error_message"`
}

// RunOptions configures Playwright execution and autonomous self-healing.
type RunOptions struct {
	SuiteDir    string
	SuiteArg    string
	Heal        bool
	MaxRetries  int
	GitHubPR    bool
	RepoSlug    string
	BaseBranch  string
	DryRunPR    bool
	ArtifactDir string
	MemoryPath  string
	Observer    func(ev HealingEvent)
}

// RunReport summarizes suite execution, healing attempts, and PR creation.
type RunReport struct {
	InitialPassed bool           `json:"initial_passed"`
	FinalPassed   bool           `json:"final_passed"`
	Failures      []TestFailure  `json:"failures,omitempty"`
	Healed        []HealingEvent `json:"healed,omitempty"`
	PRUrl         string         `json:"pr_url,omitempty"`
	Output        string         `json:"output"`
}

var (
	ansiRegex        = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	waitingLocatorRe = regexp.MustCompile(`waiting for (?:locator\(([^)]+)\)|getBy[A-Za-z]+\([^)]+\)|selector "([^"]+)")`)
	pwLineRe         = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.(?:spec|test)\.[tj]s):(\d+)`)
)

// ExecutePlaywrightSuite runs `npx playwright test` with JSON reporting and parses failures.
func ExecutePlaywrightSuite(ctx context.Context, suiteDir, suiteArg string) (passed bool, failures []TestFailure, rawOutput string, err error) {
	args := []string{"playwright", "test"}
	if suiteArg != "" {
		args = append(args, suiteArg)
	}
	args = append(args, "--reporter=json")

	cmd := exec.CommandContext(ctx, "npx", args...)
	if suiteDir != "" {
		cmd.Dir = suiteDir
	}
	outBytes, runErr := cmd.CombinedOutput()
	rawOutput = stripANSI(string(outBytes))

	if runErr == nil {
		return true, nil, rawOutput, nil
	}

	failures = parsePlaywrightJSONFailures(rawOutput, suiteDir)
	if len(failures) == 0 {
		failures = parsePlaywrightTextFailures(rawOutput, suiteDir)
	}
	return false, failures, rawOutput, nil
}

// HealSuite runs Playwright tests, visually relocates any failed locators via CDP+VLM, patches TS files, and verifies green.
func HealSuite(ctx context.Context, grounder *vlm.Client, browserOpts browser.LaunchOptions, opts RunOptions) (*RunReport, error) {
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 2
	}
	if opts.ArtifactDir == "" {
		opts.ArtifactDir = filepath.Join(".agenteye", "artifacts")
	}

	passed, failures, out, err := ExecutePlaywrightSuite(ctx, opts.SuiteDir, opts.SuiteArg)
	if err != nil {
		return nil, err
	}
	report := &RunReport{
		InitialPassed: passed,
		FinalPassed:   passed,
		Failures:      failures,
		Output:        out,
	}
	if passed || !opts.Heal {
		return report, nil
	}

	store, _ := OpenMemoryStore(opts.MemoryPath)
	ctrl, err := browser.Launch(ctx, browserOpts)
	if err != nil {
		return report, fmt.Errorf("launch browser for self-healing: %w", err)
	}
	defer ctrl.Close()

	for attempt := 0; attempt < opts.MaxRetries && !report.FinalPassed; attempt++ {
		var batch []HealingEvent
		for _, failure := range failures {
			ev, healErr := healSingleFailure(ctx, ctrl, grounder, opts, failure)
			if healErr != nil {
				continue
			}
			batch = append(batch, *ev)
		}

		// Re-run Playwright suite to verify green after patching!
		rePassed, nextFailures, reOut, _ := ExecutePlaywrightSuite(ctx, opts.SuiteDir, opts.SuiteArg)
		report.FinalPassed = rePassed
		report.Output = reOut
		for i := range batch {
			batch[i].VerifiedGreen = rePassed
			if opts.Observer != nil {
				opts.Observer(batch[i])
			}
		}
		report.Healed = append(report.Healed, batch...)
		for i := range report.Healed {
			report.Healed[i].VerifiedGreen = rePassed
		}
		if rePassed {
			break
		}
		failures = nextFailures
	}

	if opts.GitHubPR && report.FinalPassed && len(report.Healed) > 0 {
		prURL, prErr := CreateHealingPR(ctx, PROptions{
			RepoDir:    opts.SuiteDir,
			RepoSlug:   opts.RepoSlug,
			BaseBranch: opts.BaseBranch,
			DryRun:     opts.DryRunPR,
		}, report.Healed, report.Output)
		if prErr == nil {
			report.PRUrl = prURL
			for i := range report.Healed {
				report.Healed[i].PRUrl = prURL
			}
		}
	}

	if store != nil {
		for _, ev := range report.Healed {
			_ = store.Append(ev)
		}
	}
	runtime.GC()
	debug.FreeOSMemory()
	return report, nil
}

func healSingleFailure(ctx context.Context, ctrl browser.Controller, grounder *vlm.Client, opts RunOptions, f TestFailure) (*HealingEvent, error) {
	specPath := f.TestFile
	if !filepath.IsAbs(specPath) && opts.SuiteDir != "" {
		specPath = filepath.Join(opts.SuiteDir, specPath)
	}
	rawSpec, err := os.ReadFile(specPath)
	if err != nil {
		return nil, err
	}
	specSrc := string(rawSpec)
	startURL := ExtractGotoURL(specSrc)
	if startURL == "" {
		return nil, fmt.Errorf("no page.goto URL found in %s", specPath)
	}

	if err := ctrl.Navigate(ctx, startURL); err != nil {
		return nil, err
	}

	// Capture initial baseline before replay and replay steps up to failure line.
	beforeSnap, _ := ctrl.Snapshot(ctx)
	priorSteps := ExtractStepsBeforeLine(specSrc, f.Line)
	for _, ps := range priorSteps {
		_ = replayStepInBrowser(ctx, ctrl, ps)
	}

	snap, err := ctrl.Snapshot(ctx)
	if err != nil {
		return nil, err
	}

	// Provide surrounding comment/test title context for higher accuracy relocation.
	ctxHint := f.TestTitle
	lines := strings.Split(specSrc, "\n")
	if f.Line > 1 && f.Line-2 < len(lines) {
		ctxHint += " " + strings.TrimSpace(lines[f.Line-2])
	}

	var (
		oldExpr    string
		newExpr    string
		udiff      string
		strategy   string
		resilience float64
		giouScore  float64
		provider   string
		reasoning  string
		afterBytes = snap.Screenshot
	)

	errLow := strings.ToLower(f.ErrorMessage)
	switch {
	case strings.Contains(errLow, "strict mode violation"):
		updated, oldE, newE, d, pErr := PatchStrictModeInSource(specSrc, f.Line, f.FailedLocator)
		if pErr != nil {
			return nil, pErr
		}
		if err := os.WriteFile(specPath, []byte(updated), 0644); err != nil {
			return nil, err
		}
		oldExpr, newExpr, udiff = oldE, newE, d
		strategy = "StrictDisambiguation"
		resilience = 0.85
		giouScore = 1.0
		provider = "ast"
		reasoning = "refined ambiguous strict-mode locator using .first()"

	case strings.Contains(errLow, "not stable") || strings.Contains(errLow, "intercepts pointer events"):
		updated, oldE, newE, d, pErr := PatchStabilityWaitInSource(specSrc, f.Line, f.FailedLocator)
		if pErr != nil {
			return nil, pErr
		}
		if err := os.WriteFile(specPath, []byte(updated), 0644); err != nil {
			return nil, err
		}
		oldExpr, newExpr, udiff = oldE, newE, d
		strategy = "StabilityWait"
		resilience = 0.90
		giouScore = 1.0
		provider = "ast"
		reasoning = "injected web-first expect(...).toBeEnabled() stability guard"

	default:
		grounded, gErr := grounder.RelocateElement(ctx, snap, f.FailedLocator, ctxHint)
		if gErr != nil || grounded.Target == nil {
			return nil, fmt.Errorf("unable to relocate %q", f.FailedLocator)
		}
		best := synthesizer.BestLocator(*grounded.Target, snap.Elements)
		oldE, d, pErr := PatchLocatorInFile(specPath, f.Line, f.FailedLocator, best.Expression)
		if pErr != nil {
			return nil, pErr
		}
		oldExpr, newExpr, udiff = oldE, best.Expression, d
		strategy = string(best.Strategy)
		resilience = best.Resilience
		giouScore = grounded.GIoUScore
		provider = grounded.ProviderUsed
		reasoning = grounded.Reasoning
		if annotated, aErr := vlm.RenderSetOfMark(snap.Screenshot, []browser.DOMElement{*grounded.Target}); aErr == nil {
			afterBytes = annotated
		}
	}

	// Persist visual artifacts (before, after SoM annotated, perceptual diff PNG, and animated before/after GIF)
	eventID := fmt.Sprintf("heal-%d", time.Now().UnixNano())
	artDir := filepath.Join(opts.ArtifactDir, eventID)
	_ = os.MkdirAll(artDir, 0755)

	beforePath := filepath.Join(artDir, "before.png")
	afterPath := filepath.Join(artDir, "after.png")
	diffPath := filepath.Join(artDir, "diff.png")
	gifPath := filepath.Join(artDir, "diff.gif")
	if beforeSnap != nil && len(beforeSnap.Screenshot) > 0 {
		_ = os.WriteFile(beforePath, beforeSnap.Screenshot, 0644)
	}
	if len(afterBytes) > 0 {
		_ = os.WriteFile(afterPath, afterBytes, 0644)
	}

	var ssim float64
	if beforeSnap != nil && len(beforeSnap.Screenshot) > 0 && len(snap.Screenshot) > 0 {
		if vd, err := audit.CompareImages(beforeSnap.Screenshot, snap.Screenshot); err == nil {
			ssim = vd.SSIM
			_ = os.WriteFile(diffPath, vd.DiffPNG, 0644)
		}
		if gifBytes, err := audit.BuildBeforeAfterGIF(beforeSnap.Screenshot, afterBytes, 100); err == nil {
			_ = os.WriteFile(gifPath, gifBytes, 0644)
		}
	}

	return &HealingEvent{
		ID:               eventID,
		Timestamp:        time.Now().UTC(),
		TestFile:         specPath,
		TestTitle:        f.TestTitle,
		Line:             f.Line,
		OldLocator:       oldExpr,
		NewLocator:       newExpr,
		Strategy:         strategy,
		Resilience:       resilience,
		GIoUScore:        giouScore,
		ProviderUsed:     provider,
		Reasoning:        reasoning,
		CodeDiff:         udiff,
		BeforeScreenshot: beforePath,
		AfterScreenshot:  afterPath,
		DiffScreenshot:   diffPath,
		DiffGIF:          gifPath,
		VisualSSIM:       ssim,
	}, nil
}

func replayStepInBrowser(ctx context.Context, ctrl browser.Controller, ps ParsedSpecStep) error {
	_, elems, err := ctrl.ExtractDOM(ctx)
	if err != nil {
		return err
	}
	target := matchElementByPlaywrightExpr(ps.Expression, elems)
	if target == nil {
		return fmt.Errorf("replay target not found: %s", ps.Expression)
	}
	cx, cy := target.Box.Center()
	switch ps.Action {
	case "fill":
		return ctrl.Fill(ctx, cx, cy, target.CSSSelector, ps.Value)
	case "select":
		return ctrl.SelectOption(ctx, target.CSSSelector, ps.Value)
	default:
		return ctrl.Click(ctx, cx, cy)
	}
}

func matchElementByPlaywrightExpr(expr string, elems []browser.DOMElement) *browser.DOMElement {
	arg := extractFirstQuotedArg(expr)
	for i := range elems {
		e := &elems[i]
		if strings.Contains(expr, "getByTestId") && e.TestID == arg {
			return e
		}
		if strings.Contains(expr, "getByPlaceholder") && e.Placeholder == arg {
			return e
		}
		if strings.Contains(expr, "getByLabel") && e.Name == arg {
			return e
		}
		if strings.Contains(expr, "getByText") && e.Text == arg {
			return e
		}
		if strings.Contains(expr, "getByRole") && strings.Contains(expr, e.Role) {
			if strings.Contains(expr, e.Name) || strings.Contains(expr, e.Text) {
				return e
			}
		}
		if strings.Contains(expr, "locator(") {
			if arg == e.CSSSelector || arg == "#"+e.ID || strings.TrimPrefix(arg, "xpath=") == e.XPath {
				return e
			}
		}
	}
	return nil
}

type pwJSONReport struct {
	Config struct {
		RootDir string `json:"rootDir"`
	} `json:"config"`
	Suites []pwJSONSuite `json:"suites"`
}

type pwJSONSuite struct {
	Title  string        `json:"title"`
	File   string        `json:"file"`
	Specs  []pwJSONSpec  `json:"specs"`
	Suites []pwJSONSuite `json:"suites"`
}

type pwJSONSpec struct {
	Title string       `json:"title"`
	File  string       `json:"file"`
	Line  int          `json:"line"`
	Tests []pwJSONTest `json:"tests"`
}

type pwJSONErrorEntry struct {
	Message  string `json:"message"`
	Stack    string `json:"stack"`
	Location *struct {
		File   string `json:"file"`
		Line   int    `json:"line"`
		Column int    `json:"column"`
	} `json:"location,omitempty"`
}

type pwJSONTest struct {
	Results []struct {
		Status string             `json:"status"`
		Error  pwJSONErrorEntry   `json:"error"`
		Errors []pwJSONErrorEntry `json:"errors"`
	} `json:"results"`
}

func parsePlaywrightJSONFailures(raw string, suiteDir string) []TestFailure {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil
	}
	var report pwJSONReport
	if err := json.Unmarshal([]byte(raw[start:end+1]), &report); err != nil {
		return nil
	}
	baseDir := report.Config.RootDir
	if baseDir == "" {
		baseDir = suiteDir
	}

	var failures []TestFailure
	var walk func(s pwJSONSuite)
	walk = func(s pwJSONSuite) {
		for _, sp := range s.Specs {
			for _, t := range sp.Tests {
				for _, r := range t.Results {
					if r.Status == "failed" || r.Status == "timedOut" {
						var msgParts []string
						locFile := ""
						locLine := 0
						if r.Error.Message != "" || r.Error.Stack != "" {
							msgParts = append(msgParts, r.Error.Message, r.Error.Stack)
						}
						for _, ee := range r.Errors {
							if ee.Message != "" {
								msgParts = append(msgParts, ee.Message)
							}
							if ee.Stack != "" {
								msgParts = append(msgParts, ee.Stack)
							}
							if ee.Location != nil {
								if ee.Location.File != "" {
									locFile = ee.Location.File
								}
								if ee.Location.Line > 0 {
									locLine = ee.Location.Line
								}
							}
						}

						msg := stripANSI(strings.Join(msgParts, "\n"))
						loc := extractFailedLocatorFromMsg(msg)
						file := sp.File
						if locFile != "" {
							file = locFile
						}
						line := sp.Line
						if locLine > 0 {
							line = locLine
						} else if m := pwLineRe.FindStringSubmatch(msg); len(m) == 3 {
							if parsedLine, err := strconv.Atoi(m[2]); err == nil {
								line = parsedLine
							}
							if file == "" {
								file = m[1]
							}
						}
						if file != "" && !filepath.IsAbs(file) && baseDir != "" {
							file = filepath.Join(baseDir, file)
						}
						failures = append(failures, TestFailure{
							TestFile:      file,
							Line:          line,
							TestTitle:     sp.Title,
							FailedLocator: loc,
							ErrorMessage:  msg,
						})
					}
				}
			}
		}
		for _, child := range s.Suites {
			walk(child)
		}
	}
	for _, s := range report.Suites {
		walk(s)
	}
	return failures
}

func parsePlaywrightTextFailures(raw, suiteDir string) []TestFailure {
	loc := extractFailedLocatorFromMsg(raw)
	m := pwLineRe.FindStringSubmatch(raw)
	if m == nil && loc == "" {
		return nil
	}
	file := ""
	line := 0
	if len(m) == 3 {
		file = m[1]
		if !filepath.IsAbs(file) && suiteDir != "" {
			file = filepath.Join(suiteDir, file)
		}
		line, _ = strconv.Atoi(m[2])
	}
	return []TestFailure{{
		TestFile:      file,
		Line:          line,
		TestTitle:     "playwright failure",
		FailedLocator: loc,
		ErrorMessage:  raw,
	}}
}

func extractFailedLocatorFromMsg(msg string) string {
	for _, line := range strings.Split(msg, "\n") {
		if strings.Contains(line, "waiting for ") {
			idx := strings.Index(line, "waiting for ")
			rest := strings.TrimSpace(line[idx+len("waiting for "):])
			// Strip trailing action info if any
			if rest != "" {
				return rest
			}
		}
	}
	if m := waitingLocatorRe.FindStringSubmatch(msg); len(m) >= 2 {
		if m[1] != "" {
			return m[1]
		}
		if len(m) >= 3 && m[2] != "" {
			return m[2]
		}
	}
	return ""
}

func stripANSI(s string) string {
	return ansiRegex.ReplaceAllString(s, "")
}
