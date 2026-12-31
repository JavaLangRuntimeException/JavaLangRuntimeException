#!/usr/bin/env bash
# 技術ブログの管理画面（blogs.taramanji.com/admin）が使う、taramanji cloud のバケットのトークンを作り、
# SealedSecret（overlays/prod/sealed/blog-storage.yaml。コミットしてよい）にする。
# トークンはストレージの鍵（taramanji-cloud の cloud-storage-key）から導く（backend/internal/cloud/storage の Token と同じ）。
# 読み書きできるのは blog と blog-drafts だけ。鍵とトークンは画面にもファイルにも出さず、クラスターのあるマシンの外にも出さない。
# ストレージの鍵を変えたら、もう一度動かす。
# 使い方: scripts/seal-blog.sh                       クラスターのあるマシン（Mac mini）で
#         scripts/seal-blog.sh <SSH の接続先>        ほかのマシンから（kubectl と kubeseal は接続先のものを使う）
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=overlays/prod/sealed
TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT

SEAL=$(cat <<'REMOTE'
set -euo pipefail
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:$HOME/.orbstack/bin"
CTX="${KUBE_CONTEXT:-kind-taramanji}"
for c in kubectl kubeseal python3; do
  command -v "$c" >/dev/null || { echo "$c がありません。クラスターのあるマシンで動かすか、その SSH の接続先を渡してください" >&2; exit 1; }
done
kubectl config get-contexts "$CTX" >/dev/null 2>&1 || { echo "kubectl に $CTX がありません。クラスターのあるマシンで動かすか、その SSH の接続先を渡してください" >&2; exit 1; }
kubectl --context "$CTX" get secret cloud-storage-key -n taramanji-cloud -o json \
  | python3 -c '
import base64, hashlib, hmac, json, sys
key = base64.b64decode(json.load(sys.stdin)["data"]["STORAGE_MASTER_KEY"]).strip()  # cloud 側も前後の空白・改行を除いて使う
token = lambda bucket: hmac.new(key, b"bucket:" + bucket.encode(), hashlib.sha256).hexdigest()
json.dump({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "blog-storage", "namespace": "taramanji"},
           "stringData": {"BLOG_TOKEN": token("blog"), "BLOG_DRAFTS_TOKEN": token("blog-drafts")}}, sys.stdout)' \
  | kubeseal --context "$CTX" --controller-namespace kube-system --format yaml
REMOTE
)
if [ $# -gt 0 ]; then
  printf '%s\n' "$SEAL" | ssh -- "$1" bash -s > "$TMP"
else
  bash -c "$SEAL" > "$TMP"
fi
# 暗号化していないものを、コミットする場所に置かない
grep -q '^kind: SealedSecret$' "$TMP" || { echo "SealedSecret を作れませんでした" >&2; exit 1; }
cat "$TMP" > "$OUT/blog-storage.yaml"
grep -q '^  - blog-storage.yaml$' "$OUT/kustomization.yaml" 2>/dev/null || echo "  - blog-storage.yaml" >> "$OUT/kustomization.yaml"
echo "  $OUT/blog-storage.yaml"
