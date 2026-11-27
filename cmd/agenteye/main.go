package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/audit"
	"github.com/alexandrmotologa/agenteye/pkg/bench"
	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/cockpit"
	"github.com/alexandrmotologa/agenteye/pkg/config"
	"github.com/alexandrmotologa/agenteye/pkg/healer"
	"github.com/alexandrmotologa/agenteye/pkg/mcp"
	"github.com/alexandrmotologa/agenteye/pkg/synthesizer"
	"github.com/alexandrmotologa/agenteye/pkg/telemetry"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

const version = "0.2.0"

func main() {
	// Keep Go runtime heap compact to stay strictly within the 25 MB RSS ceiling.
	debug.SetMemoryLimit(16 << 20)
	debug.SetGCPercent(40)

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, _ := config.Load("")

	var err error
	switch os.Args[1] {
	case "init":
		err = cmdInit(os.Args[2:])
	case "generate":
		err = cmdGenerate(ctx, cfg, os.Args[2:])
	case "run":
		err = cmdRun(ctx, cfg, os.Args[2:])
	case "audit":
		err = cmdAudit(ctx, cfg, os.Args[2:])
	case "watch":
		err = cmdWatch(ctx, cfg, os.Args[2:])
	case "cockpit":
		err = cmdCockpit(ctx, cfg, os.Args[2:])
	case "mcp":
		err = cmdMCP(ctx, cfg, os.Args[2:])
	case "bench":
		err = cmdBench(ctx, cfg, os.Args[2:])
	case "doctor":
		err = cmdDoctor(ctx, cfg)
	case "version", "-v", "--version":
		fmt.Printf("agenteye v%s\n", version)
		return
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`agenteye - Multimodal CDP Vision Agent for Playwright Synthesis, Visual Audit & Self-Healing

Usage:
  agenteye <command> [flags]

Commands:
  init       Create .agenteye/config.json with project defaults
  generate   Synthesize a TypeScript Playwright test from a natural language story
  run        Execute a Playwright suite with autonomous self-healing and GitHub PR creation
  audit      Audit a live page for layout defects, WCAG contrast, console/network errors, and visual diffs
  watch      Record live user interactions in Chrome and emit ranked Playwright TypeScript code
  cockpit    Launch the embedded Web Cockpit server (default :8484)
  mcp        Start the Model Context Protocol (MCP) JSON-RPC server over stdio
  bench      Run the synthetic UI locator mutation self-healing benchmark
  doctor     Verify local Chrome/Edge, Node/Playwright, git/gh, and RSS memory budget
  version    Print agenteye version`)
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	outPath := fs.String("out", filepath.Join(".agenteye", "config.json"), "Config output path")
	baseURL := fs.String("url", "http://127.0.0.1:4173", "Default target URL")
	suiteDir := fs.String("suite-dir", "./examples/shop-e2e", "Default Playwright suite directory")
	repoSlug := fs.String("repo", "", "Default GitHub owner/repo")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := config.Default()
	cfg.BaseURL = *baseURL
	cfg.SuiteDir = *suiteDir
	cfg.RepoSlug = *repoSlug
	if err := config.Save(*outPath, cfg); err != nil {
		return err
	}
	fmt.Printf("Initialized agenteye config at %s\n", *outPath)
	return nil
}

func cmdGenerate(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	targetURL := fs.String("url", cfg.BaseURL, "Target web application URL")
	story := fs.String("story", "", "Natural language user story")
	outPath := fs.String("out", "./tests/generated.spec.ts", "Output Playwright .spec.ts file")
	pomClass := fs.String("pom", "", "Optional Page Object Model class name")
	testName := fs.String("test-name", "", "Optional Playwright test title")
	provider := fs.String("provider", cfg.Provider, "VLM provider: auto|ollama|anthropic|openai|heuristic")
	model := fs.String("model", cfg.Model, "VLM model identifier")
	endpoint := fs.String("endpoint", "", "Custom VLM API endpoint")
	adaptive := fs.Bool("adaptive", false, "Use closed-loop Observe->Think->Act VLM stepping when a VLM is configured")
	authState := fs.String("auth-state", cfg.AuthState, "Playwright storageState.json path for authenticated sessions")
	viewportStr := fs.String("viewport", "1440x900", "Viewport WxH")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	cdpURL := fs.String("cdp-url", "", "Attach to an existing CDP ws:// or http:// endpoint")
	useCockpit := fs.Bool("cockpit", false, "Stream live execution in Cockpit UI")
	port := fs.Int("port", cfg.CockpitPort, "Cockpit HTTP port")
	headless := fs.Bool("headless", true, "Run browser headless")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*targetURL) == "" || strings.TrimSpace(*story) == "" {
		return fmt.Errorf("--url and --story are required")
	}

	vp := parseSingleViewport(*viewportStr)
	ctrl, err := browser.Launch(ctx, browser.LaunchOptions{
		BinaryPath:       *chromeBin,
		CDPURL:           *cdpURL,
		Headless:         *headless,
		Viewport:         vp,
		StorageStatePath: *authState,
	})
	if err != nil {
		return err
	}
	defer ctrl.Close()

	grounder := vlm.NewClient(vlm.Config{
		Provider: vlm.Provider(*provider),
		Model:    *model,
		Endpoint: *endpoint,
		UseSoM:   true,
	})

	var srv *cockpit.Server
	if *useCockpit {
		srv, err = cockpit.NewServer(cockpit.Options{Port: *port, Controller: ctrl, Grounder: grounder})
		if err != nil {
			return err
		}
		uiURL, err := srv.Start(ctx)
		if err == nil {
			fmt.Printf("Cockpit live at %s\n", uiURL)
			defer srv.Close(context.Background())
		}
	}

	observer := func(step synthesizer.RecordedStep, snap *browser.PageSnapshot, grounded *vlm.GroundedAction) {
		fmt.Printf("  [step %d] %-12s -> %s (strategy=%s R=%.2f GIoU=%.2f via %s)\n",
			step.Order, step.Action, step.Locator.Expression, step.Locator.Strategy, step.Locator.Resilience, step.GIoUScore, step.ProviderUsed)
		if srv != nil && snap != nil {
			var hi *browser.Rect
			if grounded != nil && grounded.Target != nil {
				b := grounded.Target.Box
				hi = &b
			}
			srv.PublishSnapshot(snap, hi)
			srv.PublishLog("info", "generate", fmt.Sprintf("Step %d: %s", step.Order, step.Locator.Expression))
		}
	}

	var res *synthesizer.SynthesisResult
	if *adaptive {
		res, err = synthesizer.SynthesizeAdaptive(ctx, ctrl, grounder, *targetURL, *story, *testName, *pomClass, 12, observer)
	} else {
		res, err = synthesizer.Synthesize(ctx, ctrl, grounder, *targetURL, *story, *testName, *pomClass, observer)
	}
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(*outPath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, []byte(res.SpecCode), 0644); err != nil {
		return err
	}
	fmt.Printf("Generated Playwright spec: %s\n", *outPath)

	if res.POMCode != "" && *pomClass != "" {
		pomFile := filepath.Join(filepath.Dir(*outPath), toKebab(*pomClass)+".page.ts")
		if err := os.WriteFile(pomFile, []byte(res.POMCode), 0644); err != nil {
			return err
		}
		fmt.Printf("Generated Page Object: %s\n", pomFile)
	}

	if srv != nil {
		srv.PublishSynthesis(res)
	}

	fmt.Println(telemetry.Sample(cfg.MemoryBudget).Format())
	return nil
}

func cmdRun(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	suite := fs.String("suite", "", "Playwright suite path or file glob")
	dir := fs.String("dir", cfg.SuiteDir, "Playwright project working directory")
	heal := fs.Bool("heal", true, "Enable autonomous self-healing on locator failures")
	maxRetries := fs.Int("max-retries", 2, "Maximum self-healing verification passes")
	githubPR := fs.Bool("github-pr", false, "Create git branch and open GitHub PR on healed tests")
	repo := fs.String("repo", cfg.RepoSlug, "GitHub repository slug (owner/repo)")
	baseBranch := fs.String("base-branch", "", "Target PR base branch")
	dryRunPR := fs.Bool("dry-run-pr", false, "Simulate PR creation without pushing")
	provider := fs.String("provider", cfg.Provider, "VLM provider: auto|ollama|anthropic|openai|heuristic")
	model := fs.String("model", cfg.Model, "VLM model identifier")
	authState := fs.String("auth-state", cfg.AuthState, "Playwright storageState.json path")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	useCockpit := fs.Bool("cockpit", false, "Stream healing events in Cockpit UI")
	port := fs.Int("port", cfg.CockpitPort, "Cockpit HTTP port")
	if err := fs.Parse(args); err != nil {
		return err
	}

	grounder := vlm.NewClient(vlm.Config{
		Provider: vlm.Provider(*provider),
		Model:    *model,
		UseSoM:   true,
	})

	var srv *cockpit.Server
	if *useCockpit {
		var err error
		srv, err = cockpit.NewServer(cockpit.Options{Port: *port, Grounder: grounder})
		if err == nil {
			if uiURL, err := srv.Start(ctx); err == nil {
				fmt.Printf("Cockpit live at %s\n", uiURL)
				defer srv.Close(context.Background())
			}
		}
	}

	report, err := healer.HealSuite(ctx, grounder, browser.LaunchOptions{
		BinaryPath:       *chromeBin,
		Headless:         true,
		StorageStatePath: *authState,
		Viewport:         browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1},
	}, healer.RunOptions{
		SuiteDir:   *dir,
		SuiteArg:   *suite,
		Heal:       *heal,
		MaxRetries: *maxRetries,
		GitHubPR:   *githubPR,
		RepoSlug:   *repo,
		BaseBranch: *baseBranch,
		DryRunPR:   *dryRunPR,
		Observer: func(ev healer.HealingEvent) {
			fmt.Printf("  [healed] %s:%d\n    old: %s\n    new: %s (strategy=%s R=%.2f)\n",
				filepath.Base(ev.TestFile), ev.Line, ev.OldLocator, ev.NewLocator, ev.Strategy, ev.Resilience)
			if srv != nil {
				srv.PublishHealing(ev)
			}
		},
	})
	if err != nil {
		return err
	}

	if report.InitialPassed {
		fmt.Println("Playwright suite passed on initial run (no healing needed).")
	} else if report.FinalPassed {
		fmt.Printf("Playwright suite healed (%d repair(s)) and verified GREEN.\n", len(report.Healed))
		if report.PRUrl != "" {
			fmt.Printf("GitHub PR opened: %s\n", report.PRUrl)
		}
	} else {
		fmt.Println(report.Output)
		return fmt.Errorf("suite failed with %d unresolved failure(s)", len(report.Failures))
	}

	fmt.Println(telemetry.Sample(cfg.MemoryBudget).Format())
	return nil
}

func cmdAudit(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("audit", flag.ExitOnError)
	targetURL := fs.String("url", cfg.BaseURL, "Target URL to audit")
	viewportsStr := fs.String("viewports", strings.Join(cfg.Viewports, ","), "Comma-separated WxH viewports")
	reportPath := fs.String("report", "", "Optional output file path (.json, .sarif, or .html)")
	format := fs.String("format", "json", "Report output format: json|sarif|html")
	baselinePath := fs.String("baseline", "", "Optional explicit baseline PNG/JPEG screenshot")
	baselineDir := fs.String("baseline-dir", cfg.BaselineDir, "Managed baseline directory per URL and viewport")
	updateBaseline := fs.Bool("update-baseline", false, "Save current screenshots as managed viewport baselines")
	diffOut := fs.String("diff-out", "", "Optional PNG path for visual diff overlay")
	authState := fs.String("auth-state", cfg.AuthState, "Playwright storageState.json path")
	failOnDefects := fs.Bool("fail-on-defects", false, "Exit non-zero if visual defects are found")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*targetURL) == "" {
		return fmt.Errorf("--url is required")
	}

	ctrl, err := browser.Launch(ctx, browser.LaunchOptions{
		BinaryPath:       *chromeBin,
		Headless:         true,
		StorageStatePath: *authState,
	})
	if err != nil {
		return err
	}
	defer ctrl.Close()

	vps := parseViewportList(*viewportsStr)
	rep, err := audit.AuditViewports(ctx, ctrl, *targetURL, vps)
	if err != nil {
		return err
	}

	for _, vr := range rep.Viewports {
		fmt.Printf("[%s %dx%d] elements=%d capture=%dms defects=%d\n",
			vr.Viewport.Name, vr.Viewport.Width, vr.Viewport.Height, vr.Elements, vr.CaptureMs, len(vr.Defects))
		for _, d := range vr.Defects {
			fmt.Printf("  - (%s) %s: %s\n", d.Severity, d.Kind, d.Message)
		}
	}

	if *updateBaseline {
		for _, vp := range vps {
			if err := ctrl.SetViewport(ctx, vp); err == nil {
				if pngBytes, _, err := ctrl.CaptureScreenshot(ctx, "png", 0); err == nil {
					if saved, err := audit.SaveBaseline(*baselineDir, *targetURL, vp.Width, vp.Height, pngBytes); err == nil {
						fmt.Printf("Updated baseline: %s\n", saved)
					}
				}
			}
		}
	}

	effectiveBaseline := *baselinePath
	if effectiveBaseline == "" && len(vps) > 0 {
		lastVP := vps[len(vps)-1]
		managed := audit.BaselinePath(*baselineDir, *targetURL, lastVP.Width, lastVP.Height)
		if _, err := os.Stat(managed); err == nil {
			effectiveBaseline = managed
		}
	}

	if effectiveBaseline != "" && !*updateBaseline {
		baseBytes, err := os.ReadFile(effectiveBaseline)
		if err != nil {
			return fmt.Errorf("read baseline %s: %w", effectiveBaseline, err)
		}
		currBytes, _, err := ctrl.CaptureScreenshot(ctx, "png", 0)
		if err != nil {
			return err
		}
		vd, err := audit.CompareImages(baseBytes, currBytes)
		if err != nil {
			return err
		}
		fmt.Printf("Visual Diff vs %s: SSIM=%.4f MAE=%.4f changed=%.2f%% regions=%d\n",
			effectiveBaseline, vd.SSIM, vd.MeanAbsError, vd.ChangedPercent, len(vd.ChangedRegions))
		if *diffOut != "" {
			if err := os.MkdirAll(filepath.Dir(*diffOut), 0755); err == nil {
				_ = os.WriteFile(*diffOut, vd.DiffPNG, 0644)
			}
		}
	}

	if *reportPath != "" {
		if err := os.MkdirAll(filepath.Dir(*reportPath), 0755); err != nil {
			return err
		}
		var outBytes []byte
		switch strings.ToLower(*format) {
		case "sarif":
			outBytes, err = audit.RenderSARIF(rep)
		case "html":
			outBytes = audit.RenderHTMLReport(rep)
		default:
			outBytes, err = json.MarshalIndent(rep, "", "  ")
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(*reportPath, outBytes, 0644); err != nil {
			return err
		}
		fmt.Printf("Audit report (%s) written: %s\n", *format, *reportPath)
	}

	fmt.Println(telemetry.Sample(cfg.MemoryBudget).Format())
	if *failOnDefects && rep.TotalIssues > 0 {
		return fmt.Errorf("detected %d visual defect(s)", rep.TotalIssues)
	}
	return nil
}

func cmdWatch(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	targetURL := fs.String("url", cfg.BaseURL, "Target URL to open and record")
	outPath := fs.String("out", "./tests/recorded.spec.ts", "Output Playwright .spec.ts file")
	pomClass := fs.String("pom", "", "Optional Page Object Model class name")
	testName := fs.String("test-name", "Recorded user flow", "Playwright test title")
	authState := fs.String("auth-state", cfg.AuthState, "Playwright storageState.json path")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	headless := fs.Bool("headless", false, "Run Chrome headless (default false for interactive recording)")
	useCockpit := fs.Bool("cockpit", true, "Stream recorded steps to Cockpit UI")
	port := fs.Int("port", cfg.CockpitPort, "Cockpit HTTP port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*targetURL) == "" {
		return fmt.Errorf("--url is required")
	}

	ctrl, err := browser.Launch(ctx, browser.LaunchOptions{
		BinaryPath:       *chromeBin,
		Headless:         *headless,
		StorageStatePath: *authState,
		Viewport:         browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1},
	})
	if err != nil {
		return err
	}
	defer ctrl.Close()

	var srv *cockpit.Server
	if *useCockpit {
		srv, err = cockpit.NewServer(cockpit.Options{Port: *port, Controller: ctrl})
		if err == nil {
			if uiURL, err := srv.Start(ctx); err == nil {
				fmt.Printf("Cockpit live at %s\n", uiURL)
				defer srv.Close(context.Background())
			}
		}
	}

	rec := synthesizer.NewWatchRecorder(*targetURL, *testName, *pomClass)
	if err := ctrl.InstallWatchListener(ctx, func(evt browser.WatchEvent) {
		_, elems, _ := ctrl.ExtractDOM(context.Background())
		step := rec.Record(evt, elems)
		fmt.Printf("  [recorded %d] %-8s -> %s (R=%.2f)\n", step.Order, step.Action, step.Locator.Expression, step.Locator.Resilience)
		if srv != nil {
			srv.PublishSynthesis(&synthesizer.SynthesisResult{
				URL:      *targetURL,
				Steps:    rec.Steps(),
				SpecCode: rec.RenderSpec(),
			})
			srv.PublishLog("info", "watch", fmt.Sprintf("Recorded step %d: %s", step.Order, step.Locator.Expression))
		}
	}); err != nil {
		return err
	}

	if err := ctrl.Navigate(ctx, *targetURL); err != nil {
		return err
	}
	if srv != nil {
		if snap, err := ctrl.Snapshot(ctx); err == nil {
			srv.PublishSnapshot(snap, nil)
		}
	}

	fmt.Printf("Recording live actions on %s (press Ctrl+C to save %s)...\n", *targetURL, *outPath)
	<-ctx.Done()

	if err := os.MkdirAll(filepath.Dir(*outPath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, []byte(rec.RenderSpec()), 0644); err != nil {
		return err
	}
	fmt.Printf("Saved recorded Playwright spec: %s (%d step(s))\n", *outPath, len(rec.Steps()))
	return nil
}

func cmdCockpit(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("cockpit", flag.ExitOnError)
	port := fs.Int("port", cfg.CockpitPort, "HTTP & WebSocket port")
	targetURL := fs.String("url", "", "Optional initial URL to open")
	cdpURL := fs.String("cdp-url", "", "Optional existing Chrome DevTools URL")
	authState := fs.String("auth-state", cfg.AuthState, "Playwright storageState.json path")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	provider := fs.String("provider", cfg.Provider, "VLM provider")
	model := fs.String("model", cfg.Model, "VLM model")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var ctrl browser.Controller
	if *targetURL != "" || *cdpURL != "" {
		c, err := browser.Launch(ctx, browser.LaunchOptions{
			BinaryPath:       *chromeBin,
			CDPURL:           *cdpURL,
			Headless:         true,
			StorageStatePath: *authState,
			Viewport:         browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1},
		})
		if err != nil {
			return err
		}
		ctrl = c
		defer c.Close()
	}

	grounder := vlm.NewClient(vlm.Config{
		Provider: vlm.Provider(*provider),
		Model:    *model,
		UseSoM:   true,
	})

	srv, err := cockpit.NewServer(cockpit.Options{
		Port:       *port,
		Controller: ctrl,
		Grounder:   grounder,
	})
	if err != nil {
		return err
	}
	uiURL, err := srv.Start(ctx)
	if err != nil {
		return err
	}
	defer srv.Close(context.Background())

	if ctrl != nil && *targetURL != "" {
		if err := ctrl.Navigate(ctx, *targetURL); err != nil {
			srv.PublishLog("error", "browser", err.Error())
		} else if snap, err := ctrl.Snapshot(ctx); err == nil {
			srv.PublishSnapshot(snap, nil)
		}
	}

	fmt.Printf("agenteye Cockpit running at %s (Ctrl+C to stop)\n", uiURL)
	fmt.Println(telemetry.Sample(cfg.MemoryBudget).Format())

	<-ctx.Done()
	return nil
}

func cmdMCP(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	provider := fs.String("provider", cfg.Provider, "VLM provider")
	model := fs.String("model", cfg.Model, "VLM model")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	if err := fs.Parse(args); err != nil {
		return err
	}

	grounder := vlm.NewClient(vlm.Config{
		Provider: vlm.Provider(*provider),
		Model:    *model,
		UseSoM:   true,
	})
	return mcp.ServeStdio(ctx, grounder, *chromeBin)
}

func cmdBench(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	suiteDir := fs.String("dir", cfg.SuiteDir, "Directory with @playwright/test installed")
	provider := fs.String("provider", cfg.Provider, "VLM provider")
	model := fs.String("model", cfg.Model, "VLM model")
	chromeBin := fs.String("chrome-bin", "", "Path to Chrome/Chromium binary")
	jsonOut := fs.String("out", "", "Optional JSON report output file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	grounder := vlm.NewClient(vlm.Config{
		Provider: vlm.Provider(*provider),
		Model:    *model,
		UseSoM:   true,
	})

	rep, err := bench.RunMutationBenchmark(ctx, *suiteDir, grounder, *chromeBin)
	if err != nil {
		return err
	}

	fmt.Printf("Synthetic Mutation Benchmark (%d cases):\n", rep.TotalCases)
	for _, c := range rep.Cases {
		status := "FAIL"
		if c.Recovered {
			status = "PASS"
		}
		fmt.Printf("  [%s] %-24s %4dms  %s -> %s (R=%.2f)\n",
			status, c.Name, c.DurationMs, c.OldLocator, c.NewLocator, c.Resilience)
	}
	fmt.Printf("Recovery Rate: %.1f%% (%d/%d) | Avg Latency: %dms | Peak RSS: %.2f MB (budget <= %.0f MB: %v)\n",
		rep.RecoveryRate, rep.Recovered, rep.TotalCases, rep.AvgLatencyMs, rep.PeakRSSMB, cfg.MemoryBudget, rep.WithinBudget)

	if *jsonOut != "" {
		raw, _ := json.MarshalIndent(rep, "", "  ")
		_ = os.WriteFile(*jsonOut, raw, 0644)
	}
	if rep.Recovered < rep.TotalCases {
		return fmt.Errorf("benchmark recovered %d/%d cases", rep.Recovered, rep.TotalCases)
	}
	return nil
}

func cmdDoctor(ctx context.Context, cfg config.Config) error {
	fmt.Printf("agenteye v%s environment check\n", version)
	if bin, err := browser.FindBrowserBinary(); err == nil {
		fmt.Printf("  [OK] Chrome/Edge: %s\n", bin)
	} else {
		fmt.Printf("  [MISSING] Chrome/Edge: %v\n", err)
	}
	for _, tool := range []string{"node", "npx", "git", "gh"} {
		if p, err := exec.LookPath(tool); err == nil {
			fmt.Printf("  [OK] %s: %s\n", tool, p)
		} else {
			fmt.Printf("  [WARN] %s: not found on PATH\n", tool)
		}
	}
	grounder := vlm.NewClient(vlm.Config{Provider: vlm.Provider(cfg.Provider), Model: cfg.Model})
	fmt.Printf("  [OK] Active Grounding Provider: %s\n", grounder.ActiveProvider())
	fmt.Printf("  [OK] Memory: %s\n", telemetry.Sample(cfg.MemoryBudget).Format())
	_ = ctx
	_ = time.Second
	return nil
}

func parseSingleViewport(raw string) browser.Viewport {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "x")
	if len(parts) != 2 {
		return browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1}
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1}
	}
	name := "desktop"
	mobile := false
	if w <= 480 {
		name = "mobile"
		mobile = true
	} else if w >= 1800 {
		name = "wide"
	}
	return browser.Viewport{Name: name, Width: w, Height: h, Scale: 1, Mobile: mobile}
}

func parseViewportList(raw string) []browser.Viewport {
	var out []browser.Viewport
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, parseSingleViewport(item))
		}
	}
	return out
}

func toKebab(s string) string {
	var out []rune
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				out = append(out, '-')
			}
			out = append(out, r+('a'-'A'))
		} else {
			out = append(out, r)
		}
	}
	return string(out)
}
