package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/iam"
)

// S3 の口。パス形式（/<バケット>/<キー>）だけ。中身は cloud-storage にあり、許可を確かめてから流すだけ（ここにはためない）。
// できるのは、一覧・取り出す・置く・消す。マルチパート・バージョン・ACL はない

type s3Error struct {
	status        int
	code, message string
}

func (e *s3Error) Error() string { return e.code }

var errBody = errors.New("the body does not match its signature")

func (s *Service) s3Fail(w http.ResponseWriter, r *http.Request, err error) {
	e := &s3Error{http.StatusInternalServerError, "InternalError", "We encountered an internal error. Please try again."}
	switch {
	case errors.As(err, &e):
	case errors.Is(err, errBody):
		e = &s3Error{400, "XAmzContentSHA256Mismatch", "The provided 'x-amz-content-sha256' header does not match what was computed."}
	case errors.Is(err, iam.ErrExpired):
		e = &s3Error{400, "ExpiredToken", "The provided token has expired."}
	case errors.Is(err, iam.ErrCredentials):
		e = &s3Error{403, "InvalidToken", "The provided token is malformed or otherwise invalid."}
	case errors.Is(err, iam.ErrSignature), errors.Is(err, iam.ErrMissing):
		e = &s3Error{403, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided."}
	default:
		s.c.Log.Error("s3 failed", "error", err)
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(e.status)
		return
	}
	writeXML(w, e.status, struct {
		XMLName xml.Name `xml:"Error"`
		Code    string
		Message string
	}{Code: e.code, Message: e.message})
}

// isS3 は S3 の署名が付いたリクエストか
func isS3(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Authorization"), "/s3/aws4_request") || strings.Contains(r.URL.Query().Get("X-Amz-Credential"), "/s3/aws4_request")
}

func (s *Service) storage(ctx context.Context, method, bucket, key, query string, body io.Reader, length int64, header http.Header) (*http.Response, error) {
	u := s.c.StorageURL + "/b/" + url.PathEscape(bucket)
	if key != "" {
		parts := strings.Split(key, "/")
		for i := range parts {
			// in/../secret のように、許可を確かめたキーと違うファイルを指させない
			if parts[i] == "" || parts[i] == "." || parts[i] == ".." {
				return nil, &s3Error{400, "InvalidArgument", "The object key is not valid."}
			}
			parts[i] = url.PathEscape(parts[i])
		}
		u += "/" + strings.Join(parts, "/")
	}
	if query != "" {
		u += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	for _, h := range []string{"Range", "If-None-Match", "If-Modified-Since", "If-Range"} {
		if v := header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if body != nil {
		req.ContentLength = length
	}
	// 許可はここで確かめたので、ストレージには管理用のトークンで話す
	req.Header.Set("Authorization", "Bearer "+s.c.StorageToken)
	return s.c.HTTP.Do(req)
}

// PutObject は cloud-core 自身（配信ストリーム）がバケットに置く
func (s *Service) PutObject(ctx context.Context, bucket, key string, body []byte) error {
	res, err := s.storage(ctx, http.MethodPut, bucket, key, "", bytes.NewReader(body), int64(len(body)), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return errors.New("バケット " + bucket + " に置けませんでした: HTTP " + strconv.Itoa(res.StatusCode) + " " + strings.TrimSpace(string(b)))
	}
	return nil
}

// checkedBody は読みながらハッシュを計算し、最後に署名のハッシュと比べる。違えば EOF の代わりにエラーを返すので、ストレージは保存しない
type checkedBody struct {
	r    io.Reader
	sha  hash.Hash
	md5  hash.Hash
	want string
}

func (c *checkedBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.sha.Write(p[:n])
	c.md5.Write(p[:n])
	if err == io.EOF && c.want != "" && hex.EncodeToString(c.sha.Sum(nil)) != c.want {
		return n, errBody
	}
	return n, err
}

// awsChunked は aws-chunked（<16 進の長さ>[;chunk-signature=…]\r\n<中身>\r\n … 0\r\n<後ろのヘッダー>）をほどく
type awsChunked struct {
	r    *bufio.Reader
	left int64
	done bool
}

func (c *awsChunked) Read(p []byte) (int, error) {
	for c.left == 0 {
		if c.done {
			return 0, io.EOF
		}
		line, err := c.r.ReadSlice('\n')
		if err != nil || len(line) > 512 {
			return 0, errBody
		}
		size, _, _ := strings.Cut(strings.TrimSpace(string(line)), ";")
		n, err := strconv.ParseInt(size, 16, 64)
		if err != nil || n < 0 {
			return 0, errBody
		}
		if c.left = n; n == 0 {
			c.done = true
			_, _ = io.Copy(io.Discard, io.LimitReader(c.r, 8<<10))
			return 0, io.EOF
		}
	}
	n, err := c.r.Read(p[:min(int64(len(p)), c.left)])
	if c.left -= int64(n); err != nil {
		return n, errBody
	}
	if c.left == 0 {
		if b, err := c.r.ReadString('\n'); err != nil || strings.TrimSpace(b) != "" {
			return n, errBody
		}
	}
	return n, nil
}

type s3Object struct {
	Key          string
	LastModified string
	ETag         string
	Size         int64
	StorageClass string
}

type storedObject struct {
	Key      string    `json:"key"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// etag は cloud-storage が取り出すときに付けるものと同じ。中身の MD5 ではないので「-」が入り、SDK は中身と比べない
func etag(o storedObject) string { return fmt.Sprintf(`"%x-%x"`, o.Modified.UnixNano(), o.Size) }

func (s *Service) s3(w http.ResponseWriter, r *http.Request) {
	v, err := s.c.Issuer.Verify(r, nil)
	if err != nil || v.Service != "s3" {
		s.s3Fail(w, r, errors.Join(err, iam.ErrSignature))
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	action, resource := "", "bucket/"+bucket
	switch {
	case r.Method == http.MethodGet && bucket == "":
		action, resource = "s3:ListAllMyBuckets", "bucket/*"
	case key == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		action = "s3:ListBucket"
		if q.Has("location") {
			action = "s3:GetBucketLocation"
		}
	case key == "" && r.Method == http.MethodPost && q.Has("delete"):
		action, resource = "s3:DeleteObject", resource+"/*"
	case key != "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		action, resource = "s3:GetObject", resource+"/"+key
	case key != "" && r.Method == http.MethodPut:
		action, resource = "s3:PutObject", resource+"/"+key
	case key != "" && r.Method == http.MethodDelete:
		action, resource = "s3:DeleteObject", resource+"/"+key
	}
	for _, sub := range []string{"uploads", "uploadId", "acl", "tagging", "versionId", "versions", "policy", "cors", "lifecycle"} {
		if q.Has(sub) {
			action = ""
		}
	}
	if action == "" || (bucket != "" && !service.ValidName(bucket)) || r.Header.Get("X-Amz-Copy-Source") != "" {
		s.s3Fail(w, r, &s3Error{http.StatusNotImplemented, "NotImplemented", "This operation is not supported. Multipart uploads are not available; send the object in one request."})
		return
	}
	if !s.Allowed(v.Session, action, resource) {
		s.s3Fail(w, r, &s3Error{http.StatusForbidden, "AccessDenied", "User: " + service.RoleARN(v.Session.Role) + " is not authorized to perform: " + action + " on resource: " + resource})
		return
	}
	switch action {
	case "s3:ListAllMyBuckets":
		s.s3Buckets(w, r)
	case "s3:GetBucketLocation":
		writeXML(w, 200, struct {
			XMLName xml.Name `xml:"LocationConstraint"`
			V       string   `xml:",chardata"`
		}{V: service.RoleRegion})
	case "s3:ListBucket":
		s.s3List(w, r, bucket, q)
	case "s3:GetObject":
		s.s3Get(w, r, bucket, key)
	case "s3:PutObject":
		s.s3Put(w, r, v, bucket, key)
	case "s3:DeleteObject":
		if key == "" {
			s.s3DeleteMany(w, r, v, bucket)
			return
		}
		if err := s.s3Delete(r.Context(), bucket, key); err != nil {
			s.s3Fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// s3Status はストレージの応答を S3 のエラーにする
func s3Status(res *http.Response, bucket bool) error {
	if res.StatusCode < 300 || res.StatusCode == http.StatusNotModified {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	switch res.StatusCode {
	case http.StatusNotFound:
		if bucket {
			return &s3Error{404, "NoSuchBucket", "The specified bucket does not exist"}
		}
		return &s3Error{404, "NoSuchKey", "The specified key does not exist."}
	case http.StatusBadRequest:
		return &s3Error{400, "InvalidArgument", "The object key is not valid."}
	case http.StatusRequestEntityTooLarge:
		return &s3Error{400, "EntityTooLarge", "Your proposed upload exceeds the maximum allowed size"}
	case http.StatusRequestedRangeNotSatisfiable:
		return &s3Error{416, "InvalidRange", "The requested range is not satisfiable"}
	}
	return errors.New("storage: HTTP " + strconv.Itoa(res.StatusCode) + " " + strings.TrimSpace(string(b)))
}

func (s *Service) s3Buckets(w http.ResponseWriter, r *http.Request) {
	res, err := s.storage(r.Context(), http.MethodGet, "", "", "", nil, 0, nil)
	if err != nil {
		s.s3Fail(w, r, err)
		return
	}
	defer res.Body.Close()
	var in struct {
		Buckets []struct {
			Name string `json:"name"`
		} `json:"buckets"`
	}
	if err := errors.Join(s3Status(res, true), json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&in)); err != nil {
		s.s3Fail(w, r, err)
		return
	}
	type bucket struct{ Name, CreationDate string }
	out := struct {
		XMLName xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListAllMyBucketsResult"`
		Buckets []bucket `xml:"Buckets>Bucket"`
	}{}
	for _, b := range in.Buckets {
		out.Buckets = append(out.Buckets, bucket{b.Name, "2026-01-01T00:00:00.000Z"})
	}
	writeXML(w, 200, out)
}

func (s *Service) s3List(w http.ResponseWriter, r *http.Request, bucket string, q url.Values) {
	res, err := s.storage(r.Context(), http.MethodGet, bucket, "", url.Values{"prefix": {q.Get("prefix")}}.Encode(), nil, 0, nil)
	if err != nil {
		s.s3Fail(w, r, err)
		return
	}
	defer res.Body.Close()
	if err := s3Status(res, true); err != nil {
		s.s3Fail(w, r, err)
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("X-Amz-Bucket-Region", service.RoleRegion)
		return
	}
	var in struct {
		Objects []storedObject `json:"objects"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&in); err != nil {
		s.s3Fail(w, r, err)
		return
	}
	type common struct{ Prefix string }
	out := struct {
		XMLName               xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
		Name, Prefix          string
		Delimiter             string `xml:",omitempty"`
		EncodingType          string `xml:",omitempty"`
		MaxKeys, KeyCount     int
		IsTruncated           bool
		NextContinuationToken string     `xml:",omitempty"`
		NextMarker            string     `xml:",omitempty"`
		Contents              []s3Object `xml:"Contents"`
		CommonPrefixes        []common   `xml:"CommonPrefixes"`
	}{Name: bucket, Prefix: q.Get("prefix"), Delimiter: q.Get("delimiter"), EncodingType: q.Get("encoding-type"), MaxKeys: 1000}
	if n, err := strconv.Atoi(q.Get("max-keys")); err == nil && n >= 0 && n < 1000 {
		out.MaxKeys = n
	}
	// 続きは「このキーより後ろ」。前の版（V1）の marker も同じ意味
	after := q.Get("start-after") + q.Get("marker")
	if t, err := url.QueryUnescape(q.Get("continuation-token")); err == nil && t != "" {
		after = t
	}
	sort.Slice(in.Objects, func(i, j int) bool { return in.Objects[i].Key < in.Objects[j].Key })
	encode := func(v string) string {
		if q.Get("encoding-type") == "url" {
			return strings.ReplaceAll(url.QueryEscape(v), "%2F", "/")
		}
		return v
	}
	last, group := "", ""
	for _, o := range in.Objects {
		if o.Key <= after || (after != "" && out.Delimiter != "" && strings.HasSuffix(after, out.Delimiter) && strings.HasPrefix(o.Key, after)) {
			continue
		}
		rest := strings.TrimPrefix(o.Key, out.Prefix)
		i := -1
		if out.Delimiter != "" {
			i = strings.Index(rest, out.Delimiter)
		}
		if i >= 0 && group != "" && out.Prefix+rest[:i+len(out.Delimiter)] == group {
			continue
		}
		if out.KeyCount == out.MaxKeys {
			out.IsTruncated = true
			out.NextContinuationToken, out.NextMarker = url.QueryEscape(last), encode(last)
			break
		}
		out.KeyCount++
		if i >= 0 {
			group = out.Prefix + rest[:i+len(out.Delimiter)]
			out.CommonPrefixes, last = append(out.CommonPrefixes, common{encode(group)}), group
			continue
		}
		last = o.Key
		out.Contents = append(out.Contents, s3Object{Key: encode(o.Key), LastModified: o.Modified.UTC().Format("2006-01-02T15:04:05.000Z"), ETag: etag(o), Size: o.Size, StorageClass: "STANDARD"})
	}
	out.Prefix = encode(out.Prefix)
	writeXML(w, 200, out)
}

func (s *Service) s3Get(w http.ResponseWriter, r *http.Request, bucket, key string) {
	res, err := s.storage(r.Context(), r.Method, bucket, key, "", nil, 0, r.Header)
	if err != nil {
		s.s3Fail(w, r, err)
		return
	}
	defer res.Body.Close()
	if err := s3Status(res, false); err != nil {
		s.s3Fail(w, r, err)
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"} {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// body は本文を、署名と比べながら読む形にする
func (s *Service) s3Body(r *http.Request, v iam.Verified) (*checkedBody, int64) {
	b := &checkedBody{r: r.Body, sha: sha256.New(), md5: md5.New()}
	length := r.ContentLength
	if strings.HasPrefix(v.BodyHash, "STREAMING-") || strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") {
		b.r = &awsChunked{r: bufio.NewReaderSize(r.Body, 64<<10)}
		if n, err := strconv.ParseInt(r.Header.Get("X-Amz-Decoded-Content-Length"), 10, 64); err == nil {
			length = n
		} else {
			length = -1
		}
	} else if v.BodySigned() {
		b.want = v.BodyHash
	}
	return b, length
}

func (s *Service) s3Put(w http.ResponseWriter, r *http.Request, v iam.Verified, bucket, key string) {
	body, length := s.s3Body(r, v)
	var reader io.Reader = body
	if length == 0 {
		// 空の本文は net/http が読まないので、ここで確かめる
		if _, err := body.Read(make([]byte, 1)); err != nil && err != io.EOF {
			s.s3Fail(w, r, err)
			return
		}
		reader = http.NoBody
	}
	res, err := s.storage(r.Context(), http.MethodPut, bucket, key, "", reader, length, nil)
	if err != nil {
		if errors.Is(err, errBody) {
			err = errBody
		}
		s.s3Fail(w, r, err)
		return
	}
	defer res.Body.Close()
	if err := s3Status(res, true); err != nil {
		s.s3Fail(w, r, err)
		return
	}
	w.Header().Set("ETag", `"`+hex.EncodeToString(body.md5.Sum(nil))+`"`)
	w.WriteHeader(http.StatusOK)
}

func (s *Service) s3Delete(ctx context.Context, bucket, key string) error {
	res, err := s.storage(ctx, http.MethodDelete, bucket, key, "", nil, 0, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// S3 と同じ: ないキーを消しても成功
	if res.StatusCode == http.StatusNotFound {
		return nil
	}
	return s3Status(res, false)
}

func (s *Service) s3DeleteMany(w http.ResponseWriter, r *http.Request, v iam.Verified, bucket string) {
	body, _ := s.s3Body(r, v)
	b, err := io.ReadAll(io.LimitReader(body, 2<<20))
	var in struct {
		Quiet  bool
		Object []struct{ Key string }
	}
	if err != nil || xml.Unmarshal(b, &in) != nil || len(in.Object) == 0 || len(in.Object) > 1000 {
		s.s3Fail(w, r, &s3Error{400, "MalformedXML", "The XML you provided was not well-formed"})
		return
	}
	type deleted struct{ Key string }
	type failed struct{ Key, Code, Message string }
	out := struct {
		XMLName xml.Name  `xml:"http://s3.amazonaws.com/doc/2006-03-01/ DeleteResult"`
		Deleted []deleted `xml:"Deleted"`
		Error   []failed  `xml:"Error"`
	}{}
	for _, o := range in.Object {
		// まとめて消すときも、1 つずつ許可を確かめる
		if !s.Allowed(v.Session, "s3:DeleteObject", "bucket/"+bucket+"/"+o.Key) {
			out.Error = append(out.Error, failed{o.Key, "AccessDenied", "Access Denied"})
		} else if err := s.s3Delete(r.Context(), bucket, o.Key); err != nil {
			out.Error = append(out.Error, failed{o.Key, "InternalError", "The object could not be deleted"})
		} else if !in.Quiet {
			out.Deleted = append(out.Deleted, deleted{o.Key})
		}
	}
	writeXML(w, 200, out)
}
