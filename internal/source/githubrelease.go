package source

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/slice"
)

const defaultGitHubAPIBase = "https://api.github.com"

// GitHubReleaseFetcher downloads an asset from a GitHub release.
type GitHubReleaseFetcher struct {
	// APIBase overrides the GitHub API root; empty means the public API.
	APIBase string
	// client overrides the HTTP client; nil uses defaultHTTPClient.
	client *http.Client
	// assetURLRewrite, if set, rewrites an asset download URL (used in tests).
	assetURLRewrite func(string) string
	// maxBytes overrides the download size cap; 0 uses defaultMaxDownloadBytes.
	maxBytes int64
	// maxExtracted overrides the extracted size cap; 0 uses maxExtractedBytes.
	maxExtracted int64
	// selectionMode is passed through to the sliced path; the zero value is the
	// declared-platforms default.
	selectionMode slice.SelectionMode
}

type ghAsset struct {
	Name string `json:"name"`
	// APIURL is the asset's REST endpoint. Downloading it with an
	// `Accept: application/octet-stream` header works for both public and
	// private repositories, whereas browser_download_url returns 404 for
	// private repos even with a valid token.
	APIURL string `json:"url"`
}

type ghRelease struct {
	Assets []ghAsset `json:"assets"`
}

// Fetch resolves the release tag, selects the matching asset, and extracts it.
//
// A release that publishes a slice.IndexFileName asset is a sliced addon and
// takes the sliced path instead: the index names the archives, only the slices
// this project needs are downloaded, and the merged tree is still one
// directory, so nothing downstream changes.
func (f *GitHubReleaseFetcher) Fetch(ctx context.Context, spec manifest.AddonSpec) (FetchResult, error) {
	base := f.APIBase
	if base == "" {
		base = defaultGitHubAPIBase
	}
	repoParts := strings.Split(spec.Repo, "/")
	if len(repoParts) != 2 || repoParts[0] == "" || repoParts[1] == "" {
		return FetchResult{}, &output.FetchError{Err: fmt.Errorf("github-release repo %q must be owner/repo", spec.Repo)}
	}
	apiURL := fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s",
		strings.TrimRight(base, "/"),
		url.PathEscape(repoParts[0]),
		url.PathEscape(repoParts[1]),
		url.PathEscape(spec.Version))
	body, err := download(ctx, f.client, apiURL, githubHeader("application/vnd.github+json"), f.maxBytes)
	if err != nil {
		return FetchResult{}, annotateGitHubError(err)
	}
	var release ghRelease
	// Release notes are arbitrary prose, so a stray invalid byte in them does not
	// fail the fetch. Duplicate names do: which asset URL wins would be ambiguous.
	if err := json.Unmarshal(body, &release, jsontext.AllowInvalidUTF8(true)); err != nil {
		return FetchResult{}, &output.FetchError{Err: fmt.Errorf("parsing release JSON: %w", err)}
	}

	resolve := releaseSliceResolver(release.Assets, f.assetURLRewrite)
	if indexURL, sliced := slicedIndexURL(spec, resolve); sliced {
		fetcher := &slicedFetcher{
			client:         f.client,
			maxBytes:       f.maxBytes,
			maxExtracted:   f.maxExtracted,
			header:         githubHeader("application/octet-stream"),
			resolve:        resolve,
			stagingPattern: "gpm-ghrel-*",
			diagnostics:    releaseSlicedDiagnostics(spec),
			selectionMode:  f.selectionMode,
		}
		return fetcher.fetch(ctx, spec, indexURL)
	}

	asset, err := selectAsset(release.Assets, spec.Asset)
	if err != nil {
		return FetchResult{}, err
	}
	downloadURL := asset.APIURL
	if f.assetURLRewrite != nil {
		downloadURL = f.assetURLRewrite(downloadURL)
	}
	// Asset bytes are served from the asset's API URL; the octet-stream Accept
	// header tells GitHub to return the binary rather than the asset's JSON.
	archivePath, checksum, err := downloadToFile(ctx, f.client, downloadURL, githubHeader("application/octet-stream"), f.maxBytes)
	if err != nil {
		return FetchResult{}, err
	}
	defer func() { _ = os.Remove(archivePath) }()

	dir, err := os.MkdirTemp("", "gpm-ghrel-*")
	if err != nil {
		return FetchResult{}, &output.FetchError{Err: err}
	}
	guard := newExtractGuard(f.maxExtracted)
	if err := extractArchive(asset.Name, archivePath, dir, guard); err != nil {
		_ = os.RemoveAll(dir)
		return FetchResult{}, err
	}
	result := FetchResult{
		Dir:             dir,
		ResolvedVersion: spec.Version,
		Checksum:        checksum,
	}
	guard.reportSymlinks(&result)
	return result, nil
}

// selectAsset chooses the asset matching pattern. An empty pattern requires
// exactly one asset. A non-empty pattern uses path.Match glob semantics.
func selectAsset(assets []ghAsset, pattern string) (ghAsset, error) {
	var matches []ghAsset
	for _, asset := range assets {
		if pattern == "" {
			matches = append(matches, asset)
			continue
		}
		if ok, _ := path.Match(pattern, asset.Name); ok {
			matches = append(matches, asset)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return ghAsset{}, &output.FetchError{Err: fmt.Errorf("no release asset matched %q", pattern)}
	default:
		return ghAsset{}, &output.FetchError{Err: fmt.Errorf("multiple release assets matched %q; set `asset` to disambiguate", pattern)}
	}
}

// githubToken returns the GitHub API token from the environment, preferring
// GITHUB_TOKEN and falling back to GH_TOKEN. The result is empty when neither
// is set.
func githubToken() string {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	return strings.TrimSpace(token)
}

// githubHeader returns request headers with the given Accept value, including
// auth when a token is present in the environment.
func githubHeader(accept string) http.Header {
	header := http.Header{}
	header.Set("Accept", accept)
	if token := githubToken(); token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	return header
}

// annotateGitHubError adds a hint about authentication when a request fails
// with HTTP 404 and no token is configured. GitHub returns 404 (not 403) for
// private repositories that the request cannot see, so an unauthenticated 404
// is most often a missing token rather than a genuinely absent release.
func annotateGitHubError(err error) error {
	if err == nil {
		return nil
	}
	if githubToken() == "" && strings.Contains(err.Error(), "HTTP 404") {
		return &output.FetchError{Err: fmt.Errorf(
			"%w\nif this is a private repository, set GITHUB_TOKEN to authenticate "+
				"(e.g. export GITHUB_TOKEN=$(gh auth token))", err)}
	}
	return err
}

// releaseSlicedDiagnostics reports the manifest fields a sliced release ignores.
// A sliced addon's archives are named by its index, so `asset` selects nothing;
// it is reported rather than honored, because honoring it would mean installing
// one archive of a set that is only complete together.
func releaseSlicedDiagnostics(spec manifest.AddonSpec) []string {
	if spec.Asset == "" {
		return nil
	}
	return []string{fmt.Sprintf(
		"addon %q is sliced, so its archives are named by %s and `asset` (%s) is ignored",
		spec.Name, slice.IndexFileName, spec.Asset)}
}
