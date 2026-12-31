#!/usr/bin/env bash
# 技術ブログの管理画面（blogs.taramanji.com/admin）が使う、taramanji cloud のバケットのトークンを作り、
# SealedSecret（overlays/prod/sealed/blog-storage.yaml。コミットしてよい）にする。
# トークンはストレージの鍵（taramanji-cloud の cloud-storage-key）から導く（backend/internal/cloud/storage の Token と同じ）。
# 読み書きできるのは blog と blog-drafts だけ。鍵とトークンは画面にもファイルにも出さない。
# ストレージの鍵を変えたら、もう一度動かす。使い方: scripts/seal-blog.sh
set -euo pipefail
cd "$(dirname "$0")/.."
CTX="${KUBE_CONTEXT:-kind-taramanji}"
OUT=overlays/prod/sealed
kubectl --context "$CTX" get secret cloud-storage-key -n taramanji-cloud -o json \
  | python3 -c '
import base64, hashlib, hmac, json, sys
key = base64.b64decode(json.load(sys.stdin)["data"]["STORAGE_MASTER_KEY"]).strip()  # cloud 側も前後の空白・改行を除いて使う
token = lambda bucket: hmac.new(key, b"bucket:" + bucket.encode(), hashlib.sha256).hexdigest()
json.dump({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "blog-storage", "namespace": "taramanji"},
           "stringData": {"BLOG_TOKEN": token("blog"), "BLOG_DRAFTS_TOKEN": token("blog-drafts")}}, sys.stdout)' \
  | kubeseal --context "$CTX" --controller-namespace kube-system --format yaml > "$OUT/blog-storage.yaml.tmp"
mv "$OUT/blog-storage.yaml.tmp" "$OUT/blog-storage.yaml"
grep -q '^  - blog-storage.yaml$' "$OUT/kustomization.yaml" 2>/dev/null || echo "  - blog-storage.yaml" >> "$OUT/kustomization.yaml"
echo "  $OUT/blog-storage.yaml"
