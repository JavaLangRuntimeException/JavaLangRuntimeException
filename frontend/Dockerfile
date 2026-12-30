# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM node:24-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY . .
ARG VERSION=dev
ENV VITE_APP_VERSION=${VERSION}
# 生成済みの connect-es の型（src/shared/api/gen）を使う（proto は ../backend にあり、コンテキスト外のため）
RUN npm run build

# CVE-2026-123633 / CVE-2026-123007（HTTP/2）の修正版。nginx-unprivileged の修正版が出るまでは公式イメージを USER 101 で動かす
FROM nginx:1.30.7-alpine
COPY nginx.conf static-locations.conf security-headers.conf blog-bucket.conf /etc/nginx/
COPY templates /etc/nginx/templates/
# 起動のときに、コンテナの DNS を nginx の resolver に書き出す（公式イメージの仕組み。書けるのは /tmp だけ）
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1 NGINX_ENVSUBST_OUTPUT_DIR=/tmp
COPY --from=build /src/dist /usr/share/nginx/html
USER 101
EXPOSE 8080
