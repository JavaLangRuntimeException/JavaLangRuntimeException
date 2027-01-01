package webapp

import (
	"strconv"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

const (
	// PriorityClass はビルドの優先度。関数（cloud-workload）より低い: メモリが足りなくなったら、ビルドから止める
	PriorityClass = "cloud-build"
	secretUpload  = "upload-token"
	secretGit     = "git-token"
	secretEnv     = "env."
	workspace     = "/workspace"
	// ビルド 1 回の上限。過ぎたら Kubernetes が止める
	jobDeadlineSeconds = 1200
	// 終わった Job（と Pod）を残す長さ。ログはその前にバケットへ写す
	jobTTLSeconds = 3600
)

// buildScript は利用者のコマンドを動かす。インストールのコマンドが空なら、ロックファイルから選ぶ。
// root ではないので、corepack（pnpm・yarn）は /tmp に置く
const buildScript = `set -eu
mkdir -p "$HOME" /tmp/bin
export PATH="/tmp/bin:$PATH"
corepack enable --install-directory /tmp/bin 2>/dev/null || true
cd "$CLOUD_APP_DIR"
echo "node $(node --version)"
if [ -n "$CLOUD_INSTALL_COMMAND" ]; then
  echo "\$ $CLOUD_INSTALL_COMMAND"; sh -euc "$CLOUD_INSTALL_COMMAND"
elif [ -f pnpm-lock.yaml ]; then
  export npm_config_store_dir=/cache/pnpm pnpm_config_store_dir=/cache/pnpm
  echo '$ pnpm install --frozen-lockfile'; pnpm install --frozen-lockfile
elif [ -f yarn.lock ]; then
  echo '$ yarn install'; yarn install
elif [ -f package-lock.json ]; then
  echo '$ npm ci'; npm ci --no-audit --no-fund
elif [ -f package.json ]; then
  echo '$ npm install'; npm install --no-audit --no-fund
fi
if [ -n "$CLOUD_BUILD_COMMAND" ]; then
  echo "\$ $CLOUD_BUILD_COMMAND"; sh -euc "$CLOUD_BUILD_COMMAND"
elif [ -f package.json ]; then
  echo '$ npm run build --if-present'; npm run build --if-present
fi
`

type env = map[string]any

func value(name, v string) env { return env{"name": name, "value": v} }

func fromSecret(name, secret, key string, optional bool) env {
	return env{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key, "optional": optional}}}
}

// labels はビルドのものに付けるラベル
func labels(app, build string) map[string]string {
	l := map[string]string{"cloud.taramanji.com/managed-by": "cloud-ctl", service.LabelKind: service.KindWebApp, service.LabelWebApp: app}
	if build != "" {
		l[service.LabelWebAppBuild] = build
	}
	return l
}

// buildJob は 1 回分のビルドの Job。fetch → build（どちらも initContainer）→ publish の順に、同じ作業場（emptyDir）で動く。
// トークンは使う段にだけ渡す（runner.go の説明）
func (o *Operator) buildJob(app service.WebAppObject, b service.WebAppBuildObject) map[string]any {
	s, secret := app.Spec.Normalize(), objectName(app.Name)
	dir := workspace + "/src"
	appDir := dir
	if s.AppRoot != "" {
		appDir += "/" + s.AppRoot
	}
	restricted := map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []string{"ALL"}}}
	resources := func(reqCPU, reqMem, limCPU, limMem string) map[string]any {
		return map[string]any{"requests": map[string]string{"cpu": reqCPU, "memory": reqMem}, "limits": map[string]string{"cpu": limCPU, "memory": limMem}}
	}
	ws := map[string]any{"name": "workspace", "mountPath": workspace}
	tmp := map[string]any{"name": "tmp", "mountPath": "/tmp"}

	buildEnv := []env{}
	for _, e := range s.Env {
		buildEnv = append(buildEnv, value(e.Name, e.Value))
	}
	for _, r := range s.Secrets {
		buildEnv = append(buildEnv, fromSecret(r.Name, secret, secretEnv+r.Secret, false))
	}
	if _, ok := find(s.Env, func(e service.WebAppEnv) bool { return e.Name == "CI" }); !ok {
		buildEnv = append(buildEnv, value("CI", "true"))
	}
	if b.Spec.SSR {
		// Next.js に、動かすのに要るものだけを集めた standalone を出させる（ほかのフレームワークは見ない）
		if _, ok := find(s.Env, func(e service.WebAppEnv) bool { return e.Name == "NEXT_PRIVATE_STANDALONE" }); !ok {
			buildEnv = append(buildEnv, value("NEXT_PRIVATE_STANDALONE", "true"))
		}
	}
	buildEnv = append(buildEnv, value("HOME", "/tmp/home"), value("CLOUD_APP_DIR", appDir), value("CLOUD_WEBAPP", app.Name),
		value("CLOUD_BRANCH", b.Spec.Branch), value("CLOUD_COMMIT", b.Spec.Commit),
		value("CLOUD_INSTALL_COMMAND", s.InstallCommand), value("CLOUD_BUILD_COMMAND", s.BuildCommand))
	// 依存のキャッシュ（アプリごとの PVC）と、取り方。利用者が自分で決めていれば、そちらを使う
	for _, c := range [][2]string{{"npm_config_cache", "/cache/npm"}, {"YARN_CACHE_FOLDER", "/cache/yarn"}, {"COREPACK_HOME", "/cache/corepack"},
		// npm の既定は 5 分待つ。レジストリとの接続が固まると、後ろのビルドまで待たせるので、早くあきらめてやり直す
		{"npm_config_fetch_timeout", "60000"}, {"npm_config_fetch_retries", "4"}} {
		if _, ok := find(s.Env, func(e service.WebAppEnv) bool { return e.Name == c[0] }); !ok {
			buildEnv = append(buildEnv, value(c[0], c[1]))
		}
	}

	bucketURL := o.c.StorageURL + "/b/" + service.WebAppBucket(app.Name) + "/"
	pod := map[string]any{
		"restartPolicy": "Never", "priorityClassName": PriorityClass,
		"automountServiceAccountToken": false, "enableServiceLinks": false, "terminationGracePeriodSeconds": 10,
		// Pod Security の restricted。UID は Node.js のイメージの node と同じ
		"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "fsGroup": 1000, "seccompProfile": map[string]string{"type": "RuntimeDefault"}},
		"volumes": []any{
			map[string]any{"name": "workspace", "emptyDir": map[string]string{"sizeLimit": "4Gi"}},
			map[string]any{"name": "tmp", "emptyDir": map[string]string{"sizeLimit": "1Gi"}},
			map[string]any{"name": "cache", "persistentVolumeClaim": map[string]string{"claimName": objectName(app.Name)}},
		},
		"initContainers": []any{
			map[string]any{"name": "fetch", "image": o.c.RunnerImage, "env": []env{value("CLOUD_MODE", "webapp-fetch"),
				value("REPOSITORY", s.Repository), value("COMMIT", b.Spec.Commit), value("SOURCE_DIR", dir), fromSecret("GIT_TOKEN", secret, secretGit, true)},
				"resources": resources("50m", "64Mi", "1", "256Mi"), "securityContext": restricted, "volumeMounts": []any{ws},
				"terminationMessagePolicy": "FallbackToLogsOnError"},
			map[string]any{"name": "build", "image": "node:" + s.NodeVersion + "-bookworm-slim", "command": []string{"sh", "-c", buildScript}, "env": buildEnv,
				"workingDir": workspace, "resources": resources("250m", "512Mi", "2", "1536Mi"), "securityContext": restricted,
				"volumeMounts":             []any{ws, tmp, map[string]any{"name": "cache", "mountPath": "/cache"}},
				"terminationMessagePolicy": "FallbackToLogsOnError"},
		},
		"containers": []any{
			map[string]any{"name": "publish", "image": o.c.RunnerImage, "env": []env{value("CLOUD_MODE", "webapp-publish"),
				value("APP_DIR", appDir), value("OUTPUT_DIR", s.OutputDir), value("SITE_URL", bucketURL+service.WebAppSitePrefix(b.Name)),
				value("SSR", strconv.FormatBool(b.Spec.SSR)), value("SOURCE_DIR", dir), value("APP_ROOT", s.AppRoot), value("START_COMMAND", s.StartCommand),
				value("SERVER_URL", bucketURL+service.WebAppServerKey(b.Name)), fromSecret("STORAGE_TOKEN", secret, secretUpload, false)},
				"resources": resources("50m", "64Mi", "1", "256Mi"), "securityContext": restricted,
				"volumeMounts":             []any{map[string]any{"name": "workspace", "mountPath": workspace, "readOnly": true}},
				"terminationMessagePolicy": "FallbackToLogsOnError"},
		},
	}
	return map[string]any{"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": b.Name, "labels": labels(app.Name, b.Name)},
		"spec": map[string]any{
			"backoffLimit": 2, "activeDeadlineSeconds": jobDeadlineSeconds, "ttlSecondsAfterFinished": jobTTLSeconds,
			// メモリ不足の追い出しやノードの停止は、回数に数えずにやり直す。コマンドが失敗したのなら、やり直さずに終える
			"podFailurePolicy": map[string]any{"rules": []any{
				map[string]any{"action": "Ignore", "onPodConditions": []any{map[string]string{"type": "DisruptionTarget", "status": "True"}}},
				map[string]any{"action": "FailJob", "onExitCodes": map[string]any{"operator": "NotIn", "values": []int{0}}},
			}},
			"template": map[string]any{"metadata": map[string]any{"labels": labels(app.Name, b.Name)}, "spec": pod},
		}}
}

func find[T any](list []T, f func(T) bool) (T, bool) {
	for _, v := range list {
		if f(v) {
			return v, true
		}
	}
	var zero T
	return zero, false
}
