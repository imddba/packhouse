package migration

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

const (
	repositoriesPath = "service/rest/v1/repositories"
	settingsPath     = "service/rest/v1/repositorySettings"
	assetsPath       = "service/rest/v1/assets"
	maxRESTBody      = 16 << 20
	userAgent        = "packhouse-migration"
)

type Connection struct {
	URL      string
	Username string
	Password string
}

func (c Connection) validate() (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, apperr.New(apperr.Invalid, "nexus url must be an absolute http or https URL")
	}
	if u.User != nil {
		return nil, apperr.New(apperr.Invalid, "nexus url must not contain credentials")
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/"
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

type NexusRepository struct {
	Name            string
	Format          string
	Type            string
	URL             string
	RemoteURL       string
	Members         []string
	WritePolicy     string
	VersionPolicy   string
	Supported       bool
	PackhouseFormat model.Format
	PackhouseExists bool
	PackhouseType   model.RepoType
}

type Checksum struct {
	SHA1   string `json:"sha1"`
	SHA256 string `json:"sha256"`
	MD5    string `json:"md5"`
}

type Asset struct {
	ID           string   `json:"id"`
	Path         string   `json:"path"`
	DownloadURL  string   `json:"downloadUrl"`
	Repository   string   `json:"repository"`
	Format       string   `json:"format"`
	ContentType  string   `json:"contentType"`
	Checksum     Checksum `json:"checksum"`
	LastModified string   `json:"lastModified"`
	BlobCreated  string   `json:"blobCreated"`
	FileSize     int64    `json:"fileSize"`
}

func (a Asset) Modified() time.Time {
	for _, v := range []string{a.LastModified, a.BlobCreated} {
		if v == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t.UTC()
		}
		if t, err := time.Parse("2006-01-02T15:04:05.000-0700", v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

type AssetPage struct {
	Items             []Asset `json:"items"`
	ContinuationToken string  `json:"continuationToken"`
}

func PackhouseFormat(nexusFormat string) (model.Format, bool) {
	switch nexusFormat {
	case "maven2":
		return model.FormatMaven, true
	case "go":
		return model.FormatGo, true
	}
	return "", false
}

type client struct {
	base *url.URL
	conn Connection
	http *http.Client
}

func newClient(conn Connection, transport http.RoundTripper, timeout time.Duration) (*client, error) {
	base, err := conn.validate()
	if err != nil {
		return nil, err
	}
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: timeout,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       90 * time.Second,
		}
	}
	host := base.Host
	return &client{base: base, conn: conn, http: &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Host != host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}, nil
}

func (c *client) request(ctx context.Context, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "build nexus request", err)
	}
	if c.conn.Username != "" {
		req.SetBasicAuth(c.conn.Username, c.conn.Password)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, apperr.Wrap(apperr.Unavailable, "cannot reach nexus", err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		_ = resp.Body.Close()
		return nil, apperr.New(apperr.Forbidden, "nexus rejected the credentials (status "+strconv.Itoa(resp.StatusCode)+")")
	case http.StatusNotFound:
		_ = resp.Body.Close()
		return nil, apperr.New(apperr.NotFound, "nexus returned 404 for "+req.URL.Path)
	}
	_ = resp.Body.Close()
	return nil, apperr.New(apperr.BadGateway, "nexus returned status "+strconv.Itoa(resp.StatusCode))
}

func (c *client) getJSON(ctx context.Context, p string, q url.Values, out any) error {
	u := c.base.ResolveReference(&url.URL{Path: p, RawQuery: q.Encode()})
	resp, err := c.request(ctx, u.String())
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRESTBody)).Decode(out); err != nil {
		return apperr.Wrap(apperr.BadGateway, "nexus returned an unexpected response", err)
	}
	return nil
}

type repoSettings struct {
	Name    string `json:"name"`
	Format  string `json:"format"`
	Type    string `json:"type"`
	URL     string `json:"url"`
	Storage *struct {
		WritePolicy string `json:"writePolicy"`
	} `json:"storage"`
	Proxy *struct {
		RemoteURL string `json:"remoteUrl"`
	} `json:"proxy"`
	Group *struct {
		MemberNames []string `json:"memberNames"`
	} `json:"group"`
	Maven *struct {
		VersionPolicy string `json:"versionPolicy"`
	} `json:"maven"`
}

func (c *client) Repositories(ctx context.Context) ([]NexusRepository, error) {
	var raw []repoSettings
	err := c.getJSON(ctx, settingsPath, nil, &raw)
	if apperr.Is(err, apperr.NotFound) || apperr.Is(err, apperr.BadGateway) {
		raw = nil
		err = c.getJSON(ctx, repositoriesPath, nil, &raw)
	}
	if err != nil {
		return nil, err
	}
	out := make([]NexusRepository, 0, len(raw))
	for _, r := range raw {
		nr := NexusRepository{Name: r.Name, Format: r.Format, Type: r.Type, URL: r.URL}
		nr.PackhouseFormat, nr.Supported = PackhouseFormat(r.Format)
		if r.Storage != nil {
			nr.WritePolicy = r.Storage.WritePolicy
		}
		if r.Proxy != nil {
			nr.RemoteURL = r.Proxy.RemoteURL
		}
		if r.Group != nil {
			nr.Members = r.Group.MemberNames
		}
		if r.Maven != nil {
			nr.VersionPolicy = r.Maven.VersionPolicy
		}
		out = append(out, nr)
	}
	return out, nil
}

func (c *client) Assets(ctx context.Context, repo, token string) (AssetPage, error) {
	q := url.Values{"repository": {repo}}
	if token != "" {
		q.Set("continuationToken", token)
	}
	var page AssetPage
	err := c.getJSON(ctx, assetsPath, q, &page)
	return page, err
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (c *client) Open(ctx context.Context, repo, p string) (io.ReadCloser, error) {
	target := c.base.String() + "repository/" + url.PathEscape(repo) + "/" + escapePath(p)
	resp, err := c.request(ctx, target)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
