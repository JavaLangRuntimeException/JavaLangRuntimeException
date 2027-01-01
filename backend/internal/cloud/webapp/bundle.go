package webapp

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

// SSR のビルドは、サーバーの一式を 1 つの tar.gz にしてバケットに置く。動かす Pod は、起動のときに Unpack で開く。
//   - app/      サーバーのファイル
//   - start.sh  起動のしかた（作ったときに決めるので、前のビルドに戻しても同じ動き方をする）

// serverBundle は一式に入れるもの（作業場の中の from を、一式の to に置く）と、起動のしかた
type serverBundle struct {
	parts [][2]string
	dir   string
	start string
}

func (b serverBundle) script() string {
	return "set -e\ncd '" + serverDir + "/" + path.Join("app", strings.ReplaceAll(b.dir, "'", `'\''`)) + "'\n" + b.start + "\n"
}

// findServer は、ビルドしたものからサーバーを探す。appRoot は作業場（src）の中のアプリの場所
func findServer(src *os.Root, appRoot, startCommand string) (serverBundle, error) {
	isFile := func(p string) bool {
		st, err := src.Stat(path.Join(appRoot, p))
		return err == nil && st.Mode().IsRegular()
	}
	// node_modules がアプリの外（モノレポの一番上）にあることもあるので、リポジトリごと持っていく
	whole := func(start string) serverBundle {
		return serverBundle{parts: [][2]string{{".", "app"}}, dir: appRoot, start: start}
	}
	if startCommand != "" {
		return whole(startCommand), nil
	}
	// Next.js: 動かすのに要るものだけを集めた standalone（ビルドのとき NEXT_PRIVATE_STANDALONE で出させる）。
	// モノレポでは、server.js が standalone の中のアプリの場所に入る
	if st, err := src.Stat(path.Join(appRoot, ".next/standalone")); err == nil && st.IsDir() {
		base := path.Join(appRoot, ".next/standalone")
		for _, d := range []string{"", appRoot} {
			if st, err := src.Stat(path.Join(base, d, "server.js")); err == nil && st.Mode().IsRegular() {
				return serverBundle{dir: d, start: "exec node server.js", parts: [][2]string{{base, "app"},
					{path.Join(appRoot, ".next/static"), path.Join("app", d, ".next/static")}, {path.Join(appRoot, "public"), path.Join("app", d, "public")}}}, nil
			}
		}
	}
	// Nuxt・TanStack Start・SolidStart など（Nitro）は、依存も .output の中に入っている
	if isFile(".output/server/index.mjs") {
		return serverBundle{parts: [][2]string{{path.Join(appRoot, ".output"), "app/.output"}}, start: "exec node .output/server/index.mjs"}, nil
	}
	// Astro（@astrojs/node の standalone）・SvelteKit（adapter-node）
	for _, c := range [][2]string{{"dist/server/entry.mjs", "exec node dist/server/entry.mjs"}, {"build/handler.js", "exec node build"}} {
		if isFile(c[0]) {
			return whole(c[1]), nil
		}
	}
	if f, err := src.Open(path.Join(appRoot, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		err = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&pkg)
		_ = f.Close()
		if err == nil && pkg.Scripts["start"] != "" {
			return whole("exec npm start"), nil
		}
	}
	return serverBundle{}, errors.New("サーバーの起動のしかたがわかりません。起動のコマンドを入れるか、package.json に start スクリプトを足してください")
}

// 一式に入れないもの（動かすのに要らず、大きくなるだけ）
func skipInBundle(p string) bool {
	return path.Base(p) == ".git" || strings.HasSuffix(p, ".next/cache") || strings.HasSuffix(p, "node_modules/.cache")
}

func (b serverBundle) write(w io.Writer, src *os.Root) (files int, bytes int64, err error) {
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return 0, 0, err
	}
	tw := tar.NewWriter(gz)
	script := b.script()
	if err := tw.WriteHeader(&tar.Header{Name: "start.sh", Mode: 0o644, Size: int64(len(script)), Typeflag: tar.TypeReg}); err != nil {
		return 0, 0, err
	}
	if _, err := io.WriteString(tw, script); err != nil {
		return 0, 0, err
	}
	for _, part := range b.parts {
		if _, err := src.Stat(part[0]); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := fs.WalkDir(src.FS(), part[0], func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if skipInBundle(p) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			name := path.Join(part[1], strings.TrimPrefix(strings.TrimPrefix(p, part[0]), "/"))
			if part[0] == "." {
				name = path.Join(part[1], p)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			switch {
			case d.IsDir():
				return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: 0o755, Typeflag: tar.TypeDir})
			case d.Type()&fs.ModeSymlink != 0:
				// リンクは中身を読まずに、リンクのまま入れる（外を指していても、この段のものは漏れない）
				to, err := src.Readlink(p)
				if err != nil {
					return err
				}
				return tw.WriteHeader(&tar.Header{Name: name, Linkname: to, Mode: 0o777, Typeflag: tar.TypeSymlink})
			case d.Type().IsRegular():
				if bytes += info.Size(); bytes > maxSiteBytes {
					return errors.New("サーバーの一式が大きすぎます（1 GiB まで）")
				}
				files++
				if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(0o644 | info.Mode().Perm()&0o111), Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
					return err
				}
				f, err := src.Open(p)
				if err != nil {
					return err
				}
				_, err = io.Copy(tw, f)
				return errors.Join(err, f.Close())
			}
			return nil
		})
		if err != nil {
			return files, bytes, err
		}
	}
	return files, bytes, errors.Join(tw.Close(), gz.Close())
}

// BundleConfig の Dir は作業場のリポジトリ、URL は …/b/<バケット>/servers/<ビルド>.tar.gz
type BundleConfig struct {
	Dir, AppRoot, StartCommand string
	URL, Token                 string
	HTTP                       *http.Client
	Retry                      time.Duration
}

// Bundle はサーバーの一式を作りながら置く（作業場は読むだけで、書ける場所は要らない）。起動のしかたも返す
func Bundle(ctx context.Context, c BundleConfig) (start string, files int, bytes int64, err error) {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 10 * time.Minute}
	}
	src, err := os.OpenRoot(c.Dir)
	if err != nil {
		return "", 0, 0, err
	}
	defer src.Close()
	b, err := findServer(src, c.AppRoot, c.StartCommand)
	if err != nil {
		return "", 0, 0, err
	}
	deadline := time.Now().Add(c.Retry)
	for {
		files, bytes, err = c.put(ctx, src, b)
		if err == nil || time.Now().After(deadline) {
			return b.start, files, bytes, err
		}
		select {
		case <-ctx.Done():
			return b.start, files, bytes, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (c BundleConfig) put(ctx context.Context, src *os.Root, b serverBundle) (files int, bytes int64, err error) {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		var werr error
		files, bytes, werr = b.write(pw, src)
		_ = pw.CloseWithError(werr)
		done <- werr
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.URL, pr)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := c.HTTP.Do(req)
	// 途中で断られたら、書く側も止める
	_ = pr.CloseWithError(errors.New("upload stopped"))
	werr := <-done
	if err != nil {
		return files, bytes, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return files, bytes, fmt.Errorf("サーバーの一式を置けません（HTTP %d）", res.StatusCode)
	}
	return files, bytes, werr
}

// Unpack はサーバーの一式を取って dir に開く（サーバーの Pod の 1 段目。バケットのトークンを持つのはここだけ）
func Unpack(ctx context.Context, url, token, dir string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("サーバーの一式を取れません（HTTP %d）", res.StatusCode)
	}
	return untar(res.Body, dir, 0)
}
