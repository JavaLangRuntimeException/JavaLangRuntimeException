package service

import (
	"regexp"
	"strings"
)

// StreamSpec は配信ストリーム（AWS の Data Firehose にあたる）。届いた記録をためて、まとめて 1 つのファイルにし、バケットに置く
type StreamSpec struct {
	Bucket string `yaml:"bucket" json:"bucket"`
	// Prefix はキーの頭（logs/ など）。そのあとに 年/月/日/時/ が続く
	Prefix string `yaml:"prefix,omitempty" json:"prefix,omitempty"`
	// BufferSeconds たつか BufferMiB たまったら、ファイルにする
	BufferSeconds int32 `yaml:"bufferSeconds" json:"bufferSeconds"`
	BufferMiB     int32 `yaml:"bufferMiB" json:"bufferMiB"`
	Gzip          bool  `yaml:"gzip" json:"gzip"`
	// LogGroup があれば、そのロググループに届いたログも流す
	LogGroup string `yaml:"logGroup,omitempty" json:"logGroup,omitempty"`
}

var (
	prefixRe   = regexp.MustCompile(`^([A-Za-z0-9._=-]+/)*$`)
	logGroupRe = regexp.MustCompile(`^[A-Za-z0-9._/#-]{1,200}$`)
)

// ValidLogGroup は CloudWatch Logs のロググループの名前か
func ValidLogGroup(name string) bool { return logGroupRe.MatchString(name) }

func (s StreamSpec) Normalize() StreamSpec {
	s.Bucket, s.Prefix, s.LogGroup = strings.TrimSpace(s.Bucket), strings.TrimLeft(strings.TrimSpace(s.Prefix), "/"), strings.TrimSpace(s.LogGroup)
	if s.Prefix != "" && !strings.HasSuffix(s.Prefix, "/") {
		s.Prefix += "/"
	}
	if s.BufferSeconds == 0 {
		s.BufferSeconds = 300
	}
	if s.BufferMiB == 0 {
		s.BufferMiB = 5
	}
	return s
}

func (s StreamSpec) Validate(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if !ValidName(s.Bucket) {
		return fieldErr("bucket", "置き場のバケットを選んでください")
	}
	if len(s.Prefix) > 200 || !prefixRe.MatchString(s.Prefix) || strings.Contains("/"+s.Prefix, "/./") || strings.Contains("/"+s.Prefix, "/../") {
		return fieldErr("prefix", "キーの頭は logs/app/ のように、英数字と . _ = - で書いてください")
	}
	if s.BufferSeconds < 60 || s.BufferSeconds > 900 {
		return fieldErr("bufferSeconds", "ためる時間は 60〜900 秒です")
	}
	if s.BufferMiB < 1 || s.BufferMiB > 16 {
		return fieldErr("bufferMiB", "ためる大きさは 1〜16 MiB です")
	}
	if s.LogGroup != "" && !ValidLogGroup(s.LogGroup) {
		return fieldErr("logGroup", "ロググループの名前を使えません")
	}
	return nil
}
