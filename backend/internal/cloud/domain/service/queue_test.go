package service

import (
	"reflect"
	"strings"
	"testing"
)

func TestQueueYAML(t *testing.T) {
	s := QueueSpec{Trigger: &QueueTrigger{Function: "work"}, Sources: []QueueSource{{Bucket: "in", Prefix: "img/", Suffix: ".png", Events: []string{"deleted", "created"}}}}.Normalize()
	if err := s.Validate("jobs"); err != nil {
		t.Fatal(err)
	}
	y, err := RenderQueueYAML("jobs", s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseQueueYAML("jobs", y)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("%+v %v\n%s", got, err, y)
	}
	// 知らない項目・ほかの名前は断る
	for _, bad := range []string{strings.Replace(y, "maxReceives:", "extra: 1\n  maxReceives:", 1), strings.Replace(y, "name: jobs", "name: other", 1), y + "---\n" + y} {
		if _, err := ParseQueueYAML("jobs", bad); err == nil {
			t.Errorf("通った:\n%s", bad)
		}
	}
}

func TestQueueValidate(t *testing.T) {
	trigger := func(tr QueueTrigger) QueueSpec { return QueueSpec{Trigger: &tr} }
	for name, s := range map[string]QueueSpec{
		"関数を呼ぶなら 120 秒まで": {VisibilitySeconds: 121, Trigger: &QueueTrigger{Function: "work"}},
		"待つ長さ":            {VisibilitySeconds: 3601},
		"回数":              {MaxReceives: 21},
		"日数":              {RetentionDays: 15},
		"関数の名前":           trigger(QueueTrigger{Function: "A"}),
		"パス":              trigger(QueueTrigger{Function: "work", Path: "run"}),
		"同時に呼ぶ数":          trigger(QueueTrigger{Function: "work", Concurrency: 11}),
		"バケットの名前":         {Sources: []QueueSource{{Bucket: "", Events: []string{"created"}}}},
		"変更の種類がない":        {Sources: []QueueSource{{Bucket: "in"}}},
	} {
		if err := s.Normalize().Validate("jobs"); err == nil {
			t.Errorf("%s: 通った", name)
		}
	}
	if err := (QueueSpec{VisibilitySeconds: 3600}).Normalize().Validate("jobs"); err != nil {
		t.Error(err)
	}
}
