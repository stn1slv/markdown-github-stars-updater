// Package main provides the core functionality for updating GitHub star counts in Markdown and AsciiDoc files.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/go-github/v68/github"
	"golang.org/x/oauth2"
)

const (
	githubURLPrefix = "https://github.com/"
	// httpTimeout limits each GitHub API request, so a stalled request cannot hang the run.
	httpTimeout = 30 * time.Second
)

var version = "dev"

func main() {
	outPath := flag.String("out", "", "output file path (defaults to input file)")
	dryRun := flag.Bool("dry-run", false, "print updated markdown to stdout")
	showVersion := flag.Bool("version", false, "show version info and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("markdown-github-stars-updater version %s\n", version)
		return
	}

	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "Usage: markdown-github-stars-updater [flags] <path_to_file>")
		flag.PrintDefaults()
		os.Exit(1)
	}

	filePath := flag.Arg(0)

	contentBytes, err := os.ReadFile(filepath.Clean(filePath))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error reading the file:", err)
		os.Exit(1)
	}
	content := string(contentBytes)

	token, err := getAccessToken()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	client := newGitHubClient(token)

	// Select Updater based on extension
	ext := strings.ToLower(filepath.Ext(filePath))
	var updater LinkUpdater

	switch ext {
	case ".md", ".markdown":
		updater = &MarkdownUpdater{}
	case ".adoc", ".asciidoc":
		updater = &ASCIIDocUpdater{}
	default:
		// Default to Markdown for backward compatibility if no extension matches, or error out?
		// Spec says "Tool automatically detects file type or applies appropriate parsing".
		// Let's assume Markdown if unknown for now, or maybe print a warning?
		// Given the project name is "markdown-github-stars-updater", defaulting to markdown seems safe,
		// but explicit support for asciidoc is added.
		// Let's print a warning and default to markdown for now, or just fail.
		// Failing is safer to avoid corrupting other files.
		fmt.Fprintf(os.Stderr, "Unsupported file extension: %s. Supported: .md, .markdown, .adoc, .asciidoc\n", ext)
		os.Exit(1)
	}

	// 1. Find Repos
	repos, err := updater.FindRepos(content)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error finding repositories:", err)
		os.Exit(1)
	}

	// 2. Fetch Stars
	stars, err := fetchStars(context.Background(), client, repos)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error fetching star counts:", err)
		os.Exit(1)
	}

	// 3. Update Content
	updatedContent, err := updater.UpdateContent(content, stars)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error updating content:", err)
		os.Exit(1)
	}

	if *dryRun {
		fmt.Println(updatedContent)
		return
	}

	output := filePath
	if *outPath != "" {
		output = *outPath
	}

	// G306: Expect WriteFile permissions to be 0600 or less (gosec)
	// We use 0644 because this is a documentation tool and the files are usually public/shared.
	err = os.WriteFile(output, []byte(updatedContent), 0o644) //nolint:gosec
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error writing updated file:", err)
		os.Exit(1)
	}

	fmt.Println("File updated successfully.")
}

// fetchStars returns the star count for each repository URL.
// It prints a warning for each repository that is archived or has moved.
// A failure for a single repository is a warning. It returns an error on authentication
// or rate-limit failures, and when no star count could be fetched at all.
func fetchStars(ctx context.Context, client *github.Client, repos []string) (map[string]int, error) {
	stars := make(map[string]int)
	for _, repoURL := range repos {
		if _, exists := stars[repoURL]; exists {
			continue
		}
		repo, err := getRepository(ctx, client, repoURL)
		if err != nil {
			if isFatalFetchError(err) {
				return nil, fmt.Errorf("fetching stars for %s: %w", repoURL, err)
			}
			fmt.Fprintf(os.Stderr, "Warning: Could not fetch stars for %s: %v\n", repoURL, err)
			continue
		}
		stars[repoURL] = repo.GetStargazersCount()
		for _, warning := range staleWarnings(repoURL, repo) {
			fmt.Fprintln(os.Stderr, "Warning:", warning)
		}
	}
	if len(repos) > 0 && len(stars) == 0 {
		return nil, errors.New("could not fetch stars for any repository")
	}
	return stars, nil
}

// isFatalFetchError reports whether an error affects all requests (bad token or rate limit),
// so there is no point in fetching the remaining repositories.
func isFatalFetchError(err error) bool {
	var rateLimitErr *github.RateLimitError
	var abuseErr *github.AbuseRateLimitError
	if errors.As(err, &rateLimitErr) || errors.As(err, &abuseErr) {
		return true
	}
	// go-github returns 429 (secondary rate limit) as a plain ErrorResponse.
	var errResp *github.ErrorResponse
	if errors.As(err, &errResp) && errResp.Response != nil {
		code := errResp.Response.StatusCode
		return code == http.StatusUnauthorized || code == http.StatusTooManyRequests
	}
	return false
}

// staleWarnings describes why a link needs attention: the repository is archived,
// or it was renamed or transferred and the link still has the old address.
func staleWarnings(repoURL string, repo *github.Repository) []string {
	var warnings []string
	if repo.GetArchived() {
		warnings = append(warnings, repoURL+" is archived")
	}
	owner, name, err := parseRepoName(strings.TrimPrefix(repoURL, githubURLPrefix))
	fullName := repo.GetFullName()
	// GitHub ignores the letter case and a ".git" suffix in repository addresses.
	if err == nil && fullName != "" && !strings.EqualFold(owner+"/"+strings.TrimSuffix(name, ".git"), fullName) {
		warnings = append(warnings, fmt.Sprintf("%s has moved to %s%s", repoURL, githubURLPrefix, fullName))
	}
	return warnings
}

// getRepository takes a GitHub repository URL and returns the repository data.
// The client follows the redirect of a renamed or transferred repository.
func getRepository(ctx context.Context, client *github.Client, repoURL string) (*github.Repository, error) {
	if !strings.HasPrefix(repoURL, githubURLPrefix) {
		return nil, fmt.Errorf("invalid GitHub URL: %s", repoURL)
	}

	owner, repo, err := parseRepoName(repoURL[len(githubURLPrefix):])
	if err != nil {
		return nil, err
	}

	repository, _, err := client.Repositories.Get(ctx, owner, repo)
	return repository, err
}

// parseRepoName takes a path like "owner/repo" (possibly with trailing segments, query strings, or fragments)
// and returns the owner and repo parts.
func parseRepoName(repoPath string) (string, string, error) {
	// Use net/url to correctly parse query parameters and fragments
	u, err := url.Parse(repoPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to parse repository path: %w", err)
	}

	// We only care about the path part of the URL
	path := strings.TrimPrefix(u.Path, "/")
	parts := strings.SplitN(path, "/", 3) //nolint:mnd
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid repository path: %q", path)
	}
	return parts[0], parts[1], nil
}

// getAccessToken retrieves the GitHub access token from the environment variable
func getAccessToken() (string, error) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return "", errors.New("missing GITHUB_TOKEN; set a GitHub personal access token")
	}
	return token, nil
}

func newGitHubClient(token string) *github.Client {
	ctx := context.Background()
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	tc := oauth2.NewClient(ctx, ts)
	tc.Timeout = httpTimeout
	return github.NewClient(tc)
}
