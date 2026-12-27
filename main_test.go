// Package main provides the core functionality for updating GitHub star counts in Markdown and AsciiDoc files.
package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/go-github/v68/github"
)

func TestFormatStarCount(t *testing.T) {
	tests := []struct {
		stars    int
		expected string
	}{
		{999, "999"},
		{1000, "1k"},
		{2501, "2.5k"},
		{4708, "4.7k"},
		{5038, "5k"},
		{6100, "6.1k"},
		{12000, "12k"},
		{78456, "78k"},
	}

	for _, test := range tests {
		result := formatStarCount(test.stars)
		if result != test.expected {
			t.Errorf("For %d stars, expected '%s' but got '%s'", test.stars, test.expected, result)
		}
	}
}

func TestRemoveStarsInfo(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Project1 (⭐1k)", "Project1"},
		{"Project2 (⭐1.5k)", "Project2"},
		{"Project3", "Project3"},
		{"Project4 (⭐1k) (extra notes)", "Project4 (extra notes)"},
	}

	for _, test := range tests {
		output := removeStarsInfo(test.input)
		if output != test.expected {
			t.Errorf("Input: %s\nExpected: %s\nGot: %s", test.input, test.expected, output)
		}
	}
}

func TestGetAccessToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "test_token")

	token, err := getAccessToken()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if token != "test_token" {
		t.Errorf("Expected 'test_token', got '%s'", token)
	}
}

func TestGetAccessTokenMissing(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")

	_, err := getAccessToken()
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
}

func TestParseRepoName(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantOwner string
		wantRepo  string
		wantErr   bool
	}{
		{
			name:      "Simple owner/repo",
			input:     "google/go-github",
			wantOwner: "google",
			wantRepo:  "go-github",
		},
		{
			name:      "With trailing path segments",
			input:     "owner/repo/tree/main",
			wantOwner: "owner",
			wantRepo:  "repo",
		},
		{
			name:    "Single segment",
			input:   "owner",
			wantErr: true,
		},
		{
			name:    "Empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "Missing repo",
			input:   "owner/",
			wantErr: true,
		},
		{
			name:    "Missing owner",
			input:   "/repo",
			wantErr: true,
		},
		{
			name:      "With query string",
			input:     "owner/repo?tab=readme",
			wantOwner: "owner",
			wantRepo:  "repo",
		},
		{
			name:      "With fragment",
			input:     "owner/repo#installation",
			wantOwner: "owner",
			wantRepo:  "repo",
		},
		{
			name:      "With trailing path and query",
			input:     "owner/repo/tree/main?file=README.md",
			wantOwner: "owner",
			wantRepo:  "repo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, repo, err := parseRepoName(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for input %q, got nil", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if owner != tt.wantOwner || repo != tt.wantRepo {
				t.Errorf("expected (%s, %s), got (%s, %s)", tt.wantOwner, tt.wantRepo, owner, repo)
			}
		})
	}
}

func TestMarkdownFindRepos(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		expected []string
	}{
		{
			name:     "Single link",
			content:  "- [Project](https://github.com/owner/repo)",
			expected: []string{"https://github.com/owner/repo"},
		},
		{
			name:     "Multiple links",
			content:  "[A](https://github.com/a/b) and [B](https://github.com/c/d)",
			expected: []string{"https://github.com/a/b", "https://github.com/c/d"},
		},
		{
			name:     "Link with existing stars",
			content:  "[Repo (⭐100)](https://github.com/owner/repo)",
			expected: []string{"https://github.com/owner/repo"},
		},
		{
			name:     "Non-GitHub link ignored",
			content:  "[Docs](https://docs.example.com/guide)",
			expected: []string{},
		},
		{
			name:     "No links",
			content:  "Just some text without links.",
			expected: []string{},
		},
		{
			name:     "Stray bracket on an earlier line",
			content:  "Note [draft\n\nSee more\n- [A](https://github.com/a/b)",
			expected: []string{"https://github.com/a/b"},
		},
		{
			name:     "Link text wrapped over two lines is skipped",
			content:  "[Some\nProject](https://github.com/a/b)",
			expected: []string{},
		},
		{
			name:     "Link with title is skipped",
			content:  `[A](https://github.com/a/b "title")`,
			expected: []string{},
		},
	}

	updater := &MarkdownUpdater{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := updater.FindRepos(tt.content)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, got)
			}
			for i := range got {
				if got[i] != tt.expected[i] {
					t.Errorf("index %d: expected %q, got %q", i, tt.expected[i], got[i])
				}
			}
		})
	}
}

func TestMarkdownUpdateContent(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		expected string
	}{
		{
			name:     "Paragraphs before a link are not merged",
			content:  "Note [draft\n\nSee  more\n- [A](https://github.com/a/b)",
			expected: "Note [draft\n\nSee  more\n- [A (⭐5)](https://github.com/a/b)",
		},
		{
			name:     "Stray bracket on the same line",
			content:  "Note [draft  here - [A](https://github.com/a/b)",
			expected: "Note [draft  here - [A (⭐5)](https://github.com/a/b)",
		},
	}

	updater := &MarkdownUpdater{}
	stars := map[string]int{"https://github.com/a/b": 5}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := updater.UpdateContent(tt.content, stars)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

func TestFetchStars(t *testing.T) {
	jsonReply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
	ok := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusOK, `{"stargazers_count": 7}`)
	}
	notFound := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusNotFound, `{"message": "Not Found"}`)
	}
	forbidden := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusForbidden, `{"message": "Resource protected by organization SAML enforcement"}`)
	}
	unauthorized := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusUnauthorized, `{"message": "Bad credentials"}`)
	}
	tooManyRequests := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusTooManyRequests, `{"message": "Too Many Requests"}`)
	}
	primaryRateLimit := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1")
		jsonReply(w, http.StatusForbidden, `{"message": "API rate limit exceeded"}`)
	}
	secondaryRateLimit := func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusForbidden,
			`{"message": "secondary rate limit", "documentation_url": "https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
	}

	const (
		repoA = "https://github.com/o/a"
		repoB = "https://github.com/o/b"
	)

	tests := []struct {
		name         string
		handlerA     http.HandlerFunc
		handlerB     http.HandlerFunc
		repos        []string
		wantErr      bool
		wantStars    map[string]int
		wantRequests int
	}{
		{
			name:         "All succeed",
			handlerA:     ok,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantStars:    map[string]int{repoA: 7, repoB: 7},
			wantRequests: 2,
		},
		{
			name:         "Duplicate URL is fetched once",
			handlerA:     ok,
			handlerB:     ok,
			repos:        []string{repoA, repoA},
			wantStars:    map[string]int{repoA: 7},
			wantRequests: 1,
		},
		{
			name:         "No repositories",
			repos:        []string{},
			wantStars:    map[string]int{},
			wantRequests: 0,
		},
		{
			name:         "One 404 is a warning",
			handlerA:     notFound,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantStars:    map[string]int{repoB: 7},
			wantRequests: 2,
		},
		{
			name:         "One non-rate-limit 403 is a warning",
			handlerA:     forbidden,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantStars:    map[string]int{repoB: 7},
			wantRequests: 2,
		},
		{
			name:         "All fail",
			handlerA:     notFound,
			handlerB:     notFound,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 2,
		},
		{
			name:         "401 stops at once",
			handlerA:     unauthorized,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 1,
		},
		{
			name:         "401 after a success returns no partial result",
			handlerA:     ok,
			handlerB:     unauthorized,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 2,
		},
		{
			name:         "429 stops at once",
			handlerA:     tooManyRequests,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 1,
		},
		{
			name:         "Primary rate limit stops at once",
			handlerA:     primaryRateLimit,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 1,
		},
		{
			name:         "Secondary rate limit stops at once",
			handlerA:     secondaryRateLimit,
			handlerB:     ok,
			repos:        []string{repoA, repoB},
			wantErr:      true,
			wantRequests: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			count := func(h http.HandlerFunc) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					h(w, r)
				}
			}
			mux := http.NewServeMux()
			if tt.handlerA != nil {
				mux.HandleFunc("/repos/o/a", count(tt.handlerA))
			}
			if tt.handlerB != nil {
				mux.HandleFunc("/repos/o/b", count(tt.handlerB))
			}
			server := httptest.NewServer(mux)
			defer server.Close()

			client := github.NewClient(server.Client())
			baseURL, _ := url.Parse(server.URL + "/")
			client.BaseURL = baseURL

			stars, err := fetchStars(context.Background(), client, tt.repos)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got stars %v", stars)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !maps.Equal(stars, tt.wantStars) {
					t.Errorf("expected stars %v, got %v", tt.wantStars, stars)
				}
			}
			if got := int(requests.Load()); got != tt.wantRequests {
				t.Errorf("expected %d requests, got %d", tt.wantRequests, got)
			}
		})
	}
}

func TestStaleWarnings(t *testing.T) {
	const link = "https://github.com/Old/Name"
	tests := []struct {
		name     string
		link     string
		fullName string
		archived bool
		want     []string
	}{
		{"Active", link, "Old/Name", false, nil},
		{"Other letter case", link, "old/name", false, nil},
		{"Git suffix", link + ".git", "Old/Name", false, nil},
		{"Fragment", link + "#readme", "Old/Name", false, nil},
		{"No full name", link, "", false, nil},
		{"Archived", link, "Old/Name", true, []string{link + " is archived"}},
		{"Moved", link, "New/Name", false, []string{link + " has moved to https://github.com/New/Name"}},
		{"Archived and moved", link, "New/Name", true, []string{link + " is archived", link + " has moved to https://github.com/New/Name"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &github.Repository{FullName: &tt.fullName, Archived: &tt.archived}
			if got := staleWarnings(tt.link, repo); !slices.Equal(got, tt.want) {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestFetchStarsWarnings(t *testing.T) {
	const prefix = "https://github.com/o/"
	replies := map[string]string{
		"active":   `{"full_name": "o/active", "stargazers_count": 1}`,
		"archived": `{"full_name": "o/archived", "stargazers_count": 2, "archived": true}`,
		"moved":    `{"full_name": "new/moved", "stargazers_count": 3}`,
		"both":     `{"full_name": "new/both", "stargazers_count": 4, "archived": true}`,
	}
	mux := http.NewServeMux()
	for name, reply := range replies {
		mux.HandleFunc("/repos/o/"+name, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, reply)
		})
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	client := github.NewClient(server.Client())
	client.BaseURL, _ = url.Parse(server.URL + "/")

	stderrFile, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stderrFile.Close() }()
	stderr := os.Stderr
	os.Stderr = stderrFile
	defer func() { os.Stderr = stderr }()

	// "archived" is listed twice, but its warning must appear once.
	stars, err := fetchStars(context.Background(), client,
		[]string{prefix + "active", prefix + "archived", prefix + "moved", prefix + "both", prefix + "archived"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantStars := map[string]int{prefix + "active": 1, prefix + "archived": 2, prefix + "moved": 3, prefix + "both": 4}
	if !maps.Equal(stars, wantStars) {
		t.Errorf("expected stars %v, got %v", wantStars, stars)
	}

	got, err := os.ReadFile(stderrFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	want := `Warning: https://github.com/o/archived is archived
Warning: https://github.com/o/moved has moved to https://github.com/new/moved
Warning: https://github.com/o/both is archived
Warning: https://github.com/o/both has moved to https://github.com/new/both
`
	if string(got) != want {
		t.Errorf("expected stderr:\n%s\ngot:\n%s", want, got)
	}
}

// GitHub answers a request for a renamed repository with a redirect to /repositories/<id>.
func TestGetRepositoryFollowsRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/old/name", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/repositories/1", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/repositories/1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"full_name": "new/name", "stargazers_count": 7}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client := github.NewClient(server.Client())
	client.BaseURL, _ = url.Parse(server.URL + "/")

	repo, err := getRepository(context.Background(), client, "https://github.com/old/name")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.GetFullName() != "new/name" || repo.GetStargazersCount() != 7 {
		t.Errorf("expected new/name with 7 stars, got %s with %d", repo.GetFullName(), repo.GetStargazersCount())
	}
}

func TestNewGitHubClientTimeout(t *testing.T) {
	if got := newGitHubClient("tok").Client().Timeout; got != httpTimeout {
		t.Errorf("expected timeout %v, got %v", httpTimeout, got)
	}
}

// Helper to simulate the update flow for tests.
func runUpdateFlow(t *testing.T, content string, client *github.Client, updater LinkUpdater) string {
	t.Helper()

	repos, err := updater.FindRepos(content)
	if err != nil {
		t.Fatalf("FindRepos failed: %v", err)
	}

	stars := make(map[string]int)
	ctx := context.Background()
	for _, repoURL := range repos {
		repo, fetchErr := getRepository(ctx, client, repoURL)
		if fetchErr != nil {
			t.Fatalf("getRepository failed for %s: %v", repoURL, fetchErr)
		}
		stars[repoURL] = repo.GetStargazersCount()
	}

	updated, err := updater.UpdateContent(content, stars)
	if err != nil {
		t.Fatalf("UpdateContent failed: %v", err)
	}
	return updated
}

func TestUpdateStarCounts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/testowner/testrepo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"stargazers_count": 42}`)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := github.NewClient(server.Client())
	baseURL, _ := url.Parse(server.URL + "/")
	client.BaseURL = baseURL

	md := "- [TestRepo](https://github.com/testowner/testrepo)"
	updated := runUpdateFlow(t, md, client, &MarkdownUpdater{})
	expected := "- [TestRepo (⭐42)](https://github.com/testowner/testrepo)"
	if updated != expected {
		t.Errorf("expected %q, got %q", expected, updated)
	}
}

func TestUpdateStarCountsMultiple(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/owner/repo1", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"stargazers_count": 1}`)
	})
	mux.HandleFunc("/repos/owner/repo2", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"stargazers_count": 2}`)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := github.NewClient(server.Client())
	baseURL, _ := url.Parse(server.URL + "/")
	client.BaseURL = baseURL

	md := "- [R1](https://github.com/owner/repo1)\n- [R2](https://github.com/owner/repo2)"
	updated := runUpdateFlow(t, md, client, &MarkdownUpdater{})
	expected := "- [R1 (⭐1)](https://github.com/owner/repo1)\n- [R2 (⭐2)](https://github.com/owner/repo2)"
	if updated != expected {
		t.Errorf("expected %q, got %q", expected, updated)
	}
}

func TestUpdateStarCountsExistingStars(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/owner/repo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"stargazers_count": 10}`)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := github.NewClient(server.Client())
	baseURL, _ := url.Parse(server.URL + "/")
	client.BaseURL = baseURL

	md := "- [R (⭐5)](https://github.com/owner/repo)"
	updated := runUpdateFlow(t, md, client, &MarkdownUpdater{})
	expected := "- [R (⭐10)](https://github.com/owner/repo)"
	if updated != expected {
		t.Errorf("expected %q, got %q", expected, updated)
	}
}

func TestUpdateStarCountsAsciiDoc(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/testowner/adoc-repo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"stargazers_count": 99}`)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := github.NewClient(server.Client())
	baseURL, _ := url.Parse(server.URL + "/")
	client.BaseURL = baseURL

	adoc := "link:https://github.com/testowner/adoc-repo[My Repo]"
	updated := runUpdateFlow(t, adoc, client, &ASCIIDocUpdater{})
	expected := "link:https://github.com/testowner/adoc-repo[My Repo (⭐99)]"
	if updated != expected {
		t.Errorf("expected %q, got %q", expected, updated)
	}
}
