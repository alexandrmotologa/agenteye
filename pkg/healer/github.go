package healer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// PROptions configures automated branch creation, commit, push, and GitHub PR submission.
type PROptions struct {
	RepoDir    string
	RepoSlug   string // owner/repo
	BaseBranch string
	Token      string
	DryRun     bool
}

// CreateHealingPR commits healed test files to a fresh branch and opens a GitHub Pull Request.
func CreateHealingPR(ctx context.Context, opts PROptions, events []HealingEvent, testOutput string) (string, error) {
	if len(events) == 0 {
		return "", fmt.Errorf("no healing events to submit")
	}
	repoDir := opts.RepoDir
	if repoDir == "" {
		repoDir = "."
	}
	baseBranch := opts.BaseBranch
	if baseBranch == "" {
		baseBranch = detectDefaultBranch(ctx, repoDir)
	}

	branchName := fmt.Sprintf("agenteye/heal-%s", time.Now().UTC().Format("20060102-150405"))
	title := fmt.Sprintf("fix(e2e): autonomously heal %d broken Playwright locator(s)", len(events))
	body := formatPRBody(events, testOutput)

	if opts.DryRun {
		return fmt.Sprintf("dry-run://%s/%s", opts.RepoSlug, branchName), nil
	}

	if err := runGit(ctx, repoDir, "checkout", "-b", branchName); err != nil {
		return "", fmt.Errorf("git checkout -b: %w", err)
	}

	filesToAdd := make([]string, 0, len(events))
	seen := map[string]bool{}
	for _, ev := range events {
		rel := ev.TestFile
		if filepath.IsAbs(rel) {
			if r, err := filepath.Rel(repoDir, rel); err == nil {
				rel = r
			}
		}
		if !seen[rel] {
			seen[rel] = true
			filesToAdd = append(filesToAdd, rel)
		}
	}
	args := append([]string{"add"}, filesToAdd...)
	if err := runGit(ctx, repoDir, args...); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}

	if err := runGit(ctx, repoDir, "commit", "-m", title); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}
	if err := runGit(ctx, repoDir, "push", "-u", "origin", branchName); err != nil {
		return "", fmt.Errorf("git push: %w", err)
	}

	token := opts.Token
	if token == "" {
		token = firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
	}

	if token != "" && opts.RepoSlug != "" {
		return openPRViaREST(ctx, token, opts.RepoSlug, branchName, baseBranch, title, body)
	}
	return openPRViaGH(ctx, repoDir, opts.RepoSlug, baseBranch, title, body)
}

func openPRViaREST(ctx context.Context, token, repoSlug, head, base, title, body string) (string, error) {
	url := fmt.Sprintf("https://api.github.com/repos/%s/pulls", repoSlug)
	payload, _ := json.Marshal(map[string]string{
		"title": title,
		"body":  body,
		"head":  head,
		"base":  base,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("github api %d: %s", resp.StatusCode, string(raw))
	}
	var res struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	return res.HTMLURL, nil
}

func openPRViaGH(ctx context.Context, repoDir, repoSlug, base, title, body string) (string, error) {
	args := []string{"pr", "create", "--title", title, "--body", body, "--base", base}
	if repoSlug != "" {
		args = append(args, "--repo", repoSlug)
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("gh pr create: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func detectDefaultBranch(ctx context.Context, repoDir string) string {
	cmd := exec.CommandContext(ctx, "git", "symbolic-ref", "--short", "HEAD")
	cmd.Dir = repoDir
	if out, err := cmd.Output(); err == nil {
		b := strings.TrimSpace(string(out))
		if b != "" {
			return b
		}
	}
	return "main"
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func formatPRBody(events []HealingEvent, testOutput string) string {
	var sb strings.Builder
	sb.WriteString("## Autonomous Playwright Self-Healing Report\n\n")
	sb.WriteString("`agenteye` detected broken Playwright locators, inspected the live DOM and rendered viewport, and verified the updated tests pass.\n\n")
	sb.WriteString("| File | Line | Old Locator | Healed Locator | Strategy | Resilience |\n")
	sb.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, ev := range events {
		sb.WriteString(fmt.Sprintf("| `%s` | %d | `%s` | `%s` | %s | %.2f |\n",
			filepath.Base(ev.TestFile), ev.Line, ev.OldLocator, ev.NewLocator, ev.Strategy, ev.Resilience))
	}
	sb.WriteString("\n### Code Diffs\n")
	for _, ev := range events {
		sb.WriteString(fmt.Sprintf("#### `%s` (%s)\n```diff\n%s```\n", filepath.Base(ev.TestFile), ev.Reasoning, ev.CodeDiff))
	}
	if strings.TrimSpace(testOutput) != "" {
		snippet := testOutput
		if len(snippet) > 1500 {
			snippet = snippet[len(snippet)-1500:]
		}
		sb.WriteString("\n### Verification Run\n```\n" + snippet + "\n```\n")
	}
	return sb.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
