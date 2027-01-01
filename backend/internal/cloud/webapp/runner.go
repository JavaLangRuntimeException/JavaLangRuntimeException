package webapp

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// ビルドの Job の中で、cloud のイメージが受け持つ 2 つの段（あいだの build は Node.js のイメージで利用者のコマンドを動かす）。
//   - Fetch:   リポジトリの 1 コミットを GitHub から取り、作業場に開く（リポジトリのトークンを持つのはここだけ）
//   - Publish: 出力先のファイルを、このアプリのバケットに置く（バケットのトークンを持つのはここだけ）
// 利用者のコマンド（npm の依存も含む）が動く build には、どちらのトークンも渡さない

const (
	maxSourceBytes = 1 << 30
	maxSiteBytes   = 1 << 30
	maxSiteFiles   = 20000
)

// FetchConfig の API・Codeload はテストで差し替える
type FetchConfig struct {
	API, Codeload             string
	Repository, Commit, Token string
	Dir                       string
	HTTP                      *http.Client
}

// Fetch は tarball を取って Dir に開く
func Fetch(ctx context.Context, c FetchConfig) error {
	if c.API == "" {
		c.API = "https://api.github.com"
	}
	if c.Codeload == "" {
		c.Codeload = "https://codeload.github.com"
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	// トークンなしの API は 1 時間に 60 回までなので、公開のリポジトリは codeload から取る
	u := c.Codeload + "/" + c.Repository + "/tar.gz/" + c.Commit
	if c.Token != "" {
		u = c.API + "/repos/" + c.Repository + "/tarball/" + c.Commit
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		// 別のホスト（codeload）へのリダイレクトでは、Go が Authorization を落とす
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("リポジトリを取れません（HTTP %d）。非公開なら、Contents を読めるトークンのシークレットを選んでください", res.StatusCode)
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return err
	}
	return untar(res.Body, c.Dir, 1)
}

// untar は先頭の strip 階層（GitHub の tarball の <owner>-<repo>-<sha>/）を落として開く。os.Root なので dir の外には書けない
func untar(r io.Reader, dir string, strip int) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	left := int64(maxSourceBytes)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := h.Name
		for range strip {
			_, name, _ = strings.Cut(name, "/")
		}
		if name = strings.TrimSuffix(name, "/"); name == "" {
			continue
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("リポジトリに扱えないパス %q があります", h.Name)
		}
		if d := path.Dir(name); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		case tar.TypeReg:
			if left -= h.Size; left < 0 {
				return errors.New("大きすぎます（1 GiB まで）")
			}
			var f *os.File
			if f, err = root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644|fs.FileMode(h.Mode)&0o111); err == nil {
				_, err = io.Copy(f, tr)
				err = errors.Join(err, f.Close())
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

// PublishConfig の Dir はアプリの場所（リポジトリ + appRoot）、OutputDir は空なら自動で探す
type PublishConfig struct {
	Dir, OutputDir string
	// URL は http://cloud-storage…:8080/b/<バケット>/sites/<ビルド>
	URL, Token string
	HTTP       *http.Client
	Log        *slog.Logger
	// Retry は 1 つのファイルをやり直す長さ（作ったばかりのバケットは、使えるまで 15 秒ほどかかる）
	Retry time.Duration
}

// 出力先を自動で探す順（Vite・Astro / CRA / Next.js の静的書き出し / Eleventy / VitePress など）
var outputCandidates = []string{"dist", "build", "out", "_site", ".output/public", ".vitepress/dist"}

func findOutput(root *os.Root, want string) (string, error) {
	isDir := func(p string) bool { st, err := root.Stat(p); return err == nil && st.IsDir() }
	isFile := func(p string) bool { st, err := root.Stat(p); return err == nil && st.Mode().IsRegular() }
	if want != "" {
		if !isDir(want) {
			return "", fmt.Errorf("出力先 %s がありません。ビルドのコマンドと出力先を確かめてください", want)
		}
		return want, nil
	}
	for _, c := range outputCandidates {
		if isFile(c + "/index.html") {
			return c, nil
		}
	}
	// ビルドのない素の HTML のサイト
	if !isFile("package.json") && isFile("index.html") {
		return ".", nil
	}
	return "", fmt.Errorf("index.html のある出力先が見つかりません（%s を探しました）。出力先を指定してください。サーバーで動かすアプリなら、動かし方を「サーバー（SSR）」にしてください", strings.Join(outputCandidates, "・"))
}

// Publish は出力先のファイルを全部置き、数と大きさを返す
func Publish(ctx context.Context, c PublishConfig) (files int, bytes int64, err error) {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 5 * time.Minute}
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	// os.Root で開く: ビルドが出力先に外を指すシンボリックリンク（/proc/self/environ など）を作っても、
	// この段の持つトークンやファイルは読まれない
	app, err := os.OpenRoot(c.Dir)
	if err != nil {
		return 0, 0, err
	}
	defer app.Close()
	out, err := findOutput(app, c.OutputDir)
	if err != nil {
		return 0, 0, err
	}
	root, err := app.OpenRoot(out)
	if err != nil {
		return 0, 0, err
	}
	defer root.Close()
	c.Log.Info("publish", "output", out)
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) && p != "." {
				return fs.SkipDir
			}
			return nil
		}
		// 隠しファイル（.env など）は配らない
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		st, err := root.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			c.Log.Warn("skip", "file", p, "reason", "ふつうのファイルではないか、出力先の外を指しています")
			return nil
		}
		files++
		if bytes += st.Size(); files > maxSiteFiles || bytes > maxSiteBytes {
			return fmt.Errorf("サイトが大きすぎます（%d ファイル・1 GiB まで）", maxSiteFiles)
		}
		return c.put(ctx, root, p)
	})
	if err == nil && files == 0 {
		err = fmt.Errorf("出力先 %s にファイルがありません", out)
	}
	return files, bytes, err
}

func skipDir(name string) bool {
	return name == "node_modules" || (strings.HasPrefix(name, ".") && name != ".well-known")
}

func (c PublishConfig) put(ctx context.Context, root *os.Root, key string) error {
	deadline := time.Now().Add(c.Retry)
	for {
		err := c.putOnce(ctx, root, key)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		c.Log.Info("retry", "file", key, "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (c PublishConfig) putOnce(ctx context.Context, root *os.Root, key string) error {
	f, err := root.Open(key)
	if err != nil {
		return err
	}
	defer f.Close()
	segs := strings.Split(key, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.URL+"/"+strings.Join(segs, "/"), f)
	if err != nil {
		return err
	}
	if st, err := f.Stat(); err == nil {
		if req.ContentLength = st.Size(); st.Size() == 0 {
			req.Body = http.NoBody
		}
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%s を置けません（HTTP %d）", key, res.StatusCode)
	}
	return nil
}
