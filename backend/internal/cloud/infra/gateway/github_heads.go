package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/pkg/util/httpx"
)

// GitHubHeads はブランチの先頭を、git の smart HTTP（git ls-remote と同じもの）で読む。
// REST API はトークンなしだと 1 時間に 60 回までで、30 秒ごとに見るには足りない。1 回で全部のブランチがわかる
type GitHubHeads struct {
	http *http.Client
	base string
}

func NewGitHubHeads(base string) *GitHubHeads {
	if base == "" {
		base = "https://github.com"
	}
	return &GitHubHeads{http: httpx.New(15 * time.Second), base: base}
}

func (g *GitHubHeads) Heads(ctx context.Context, repository, token string) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+"/"+repository+".git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	}
	res, err := g.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("リポジトリ %s を読めません: %w", repository, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		// GitHub は、ないリポジトリと読めないリポジトリを区別しない
		return nil, fmt.Errorf("リポジトリ %s がないか、読めません。非公開なら、Contents を読めるトークンのシークレットを選んでください", repository)
	default:
		return nil, fmt.Errorf("リポジトリ %s を読めません（HTTP %d）", repository, res.StatusCode)
	}
	return parseRefs(io.LimitReader(res.Body, 32<<20))
}

// parseRefs は pkt-line（4 桁の 16 進の長さ + 本文。0000 は区切り）から refs/heads/ を拾う
func parseRefs(r io.Reader) (map[string]string, error) {
	br, out := bufio.NewReader(r), map[string]string{}
	for {
		head := make([]byte, 4)
		if _, err := io.ReadFull(br, head); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		n, err := strconv.ParseUint(string(head), 16, 16)
		if err != nil {
			return nil, errors.New("GitHub の応答が git のものではありません")
		}
		if n <= 4 {
			continue
		}
		line := make([]byte, n-4)
		if _, err := io.ReadFull(br, line); err != nil {
			return nil, err
		}
		// 1 行目だけ、\0 のあとに機能の一覧が付く
		text, _, _ := strings.Cut(strings.TrimRight(string(line), "\n"), "\x00")
		sha, ref, _ := strings.Cut(text, " ")
		if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok && service.ValidCommit(sha) {
			out[b] = sha
		}
	}
}
