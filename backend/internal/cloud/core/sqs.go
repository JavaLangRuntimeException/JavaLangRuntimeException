package core

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/javalangruntimeexception/taramanji/backend/internal/cloud/domain/service"
)

// SQS の口（JSON プロトコル、AmazonSQS.*）。メッセージは cloud-queue が持ち、ここは形を直して渡すだけ

type sqsInput struct {
	QueueUrl, QueueName, QueueNamePrefix string
	MessageBody                          string
	DelaySeconds                         int
	MaxNumberOfMessages, WaitTimeSeconds int
	ReceiptHandle                        string
	MessageAttributes                    map[string]any
	Entries                              []struct {
		Id, MessageBody, ReceiptHandle string
		DelaySeconds                   int
		MessageAttributes              map[string]any
	}
}

type queueMessage struct {
	ID         string    `json:"id"`
	Receipt    string    `json:"receipt"`
	Body       string    `json:"body"`
	BodyBase64 string    `json:"bodyBase64"`
	Receives   int32     `json:"receives"`
	SentAt     time.Time `json:"sentAt"`
}

func awsErr(code, message string) error { return &apiError{code, message} }

// apiError は AWS の JSON プロトコルのエラー
type apiError struct{ Code, Message string }

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func md5Hex(s string) string { sum := md5.Sum([]byte(s)); return hex.EncodeToString(sum[:]) }

func (s *Service) queue(ctx context.Context, method, path, contentType, body string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.c.QueueURL+path, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.c.QueueToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	var e struct {
		Message string `json:"message"`
	}
	switch {
	case res.StatusCode == http.StatusNotFound && method == http.MethodDelete:
		return awsErr("com.amazonaws.sqs#ReceiptHandleIsInvalid", "The input receipt handle is invalid or has expired.")
	case res.StatusCode == http.StatusNotFound:
		return awsErr("com.amazonaws.sqs#QueueDoesNotExist", "The specified queue does not exist.")
	case res.StatusCode == http.StatusTooManyRequests:
		return awsErr("com.amazonaws.sqs#OverLimit", "The queue is full.")
	case res.StatusCode >= 400 && res.StatusCode < 500:
		_ = json.Unmarshal(b, &e)
		return awsErr("com.amazonaws.sqs#InvalidParameterValue", e.Message)
	case res.StatusCode >= 500:
		return fmt.Errorf("queue %s: HTTP %d", path, res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// SendToQueue は cloud-core 自身（スケジュール）がキューに入れる
func (s *Service) SendToQueue(ctx context.Context, queue, contentType, body string) error {
	return s.queue(ctx, http.MethodPost, "/q/"+url.PathEscape(queue), contentType, body, nil)
}

func (s *Service) sqsSend(ctx context.Context, name, body string, delay int, attributes map[string]any) (map[string]any, error) {
	if body == "" || !utf8.ValidString(body) {
		return nil, awsErr("com.amazonaws.sqs#InvalidMessageContents", "The message body must be valid text and not empty.")
	}
	if len(attributes) > 0 {
		// 黙って落とすと、受ける側で「来ない」ことに気づけない
		return nil, awsErr("com.amazonaws.sqs#UnsupportedOperation", "Message attributes are not supported. Put them in the message body.")
	}
	contentType := "text/plain; charset=utf-8"
	if json.Valid([]byte(body)) {
		contentType = "application/json"
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := s.queue(ctx, http.MethodPost, "/q/"+name+"?delay="+strconv.Itoa(delay), contentType, body, &out); err != nil {
		return nil, err
	}
	return map[string]any{"MessageId": out.ID, "MD5OfMessageBody": md5Hex(body)}, nil
}

func (s *Service) sqs(ctx context.Context, host, op string, body []byte, allow func(action, resource string) error) (any, error) {
	var in sqsInput
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&in); err != nil {
		return nil, awsErr("com.amazon.coral.service#SerializationException", "The request body could not be read")
	}
	urlOf := func(name string) string { return "http://" + host + "/000000000000/" + name }
	name := in.QueueName
	if in.QueueUrl != "" {
		name = path.Base(in.QueueUrl)
	}
	if op == "ListQueues" {
		if err := allow("sqs:ListQueues", "queue/*"); err != nil {
			return nil, err
		}
		urls := []string{}
		for _, n := range s.queueNames() {
			if strings.HasPrefix(n, in.QueueNamePrefix) {
				urls = append(urls, urlOf(n))
			}
		}
		return map[string]any{"QueueUrls": urls}, nil
	}
	if !service.ValidName(name) {
		return nil, awsErr("com.amazonaws.sqs#QueueDoesNotExist", "The specified queue does not exist.")
	}
	// まとめて送る・消すは、1 つずつと同じ許可（AWS と同じ）
	if err := allow("sqs:"+strings.TrimSuffix(op, "Batch"), "queue/"+name); err != nil {
		return nil, err
	}
	p := "/q/" + name
	switch op {
	case "GetQueueUrl":
		for _, n := range s.queueNames() {
			if n == name {
				return map[string]any{"QueueUrl": urlOf(name)}, nil
			}
		}
		return nil, awsErr("com.amazonaws.sqs#QueueDoesNotExist", "The specified queue does not exist.")
	case "SendMessage":
		return s.sqsSend(ctx, name, in.MessageBody, in.DelaySeconds, in.MessageAttributes)
	case "ReceiveMessage":
		var got struct {
			Messages []queueMessage `json:"messages"`
		}
		if err := s.queue(ctx, http.MethodPost, fmt.Sprintf("%s/receive?max=%d&wait=%d", p, max(in.MaxNumberOfMessages, 1), in.WaitTimeSeconds), "", "", &got); err != nil {
			return nil, err
		}
		list := []map[string]any{}
		for _, m := range got.Messages {
			text := m.Body
			if m.BodyBase64 != "" {
				text = m.BodyBase64
			}
			list = append(list, map[string]any{"MessageId": m.ID, "ReceiptHandle": m.Receipt, "Body": text, "MD5OfBody": md5Hex(text),
				"Attributes": map[string]string{"ApproximateReceiveCount": strconv.Itoa(int(m.Receives)), "SentTimestamp": strconv.FormatInt(m.SentAt.UnixMilli(), 10)}})
		}
		if len(list) == 0 {
			return map[string]any{}, nil
		}
		return map[string]any{"Messages": list}, nil
	case "DeleteMessage":
		return map[string]any{}, s.queue(ctx, http.MethodDelete, p+"/messages/"+url.PathEscape(in.ReceiptHandle), "", "", nil)
	case "SendMessageBatch", "DeleteMessageBatch":
		if len(in.Entries) == 0 || len(in.Entries) > 10 {
			return nil, awsErr("com.amazonaws.sqs#TooManyEntriesInBatchRequest", "A batch must have 1 to 10 entries.")
		}
		ok, failed := []map[string]any{}, []map[string]any{}
		for _, e := range in.Entries {
			res, err := map[string]any{}, error(nil)
			if op == "SendMessageBatch" {
				res, err = s.sqsSend(ctx, name, e.MessageBody, e.DelaySeconds, e.MessageAttributes)
			} else {
				err = s.queue(ctx, http.MethodDelete, p+"/messages/"+url.PathEscape(e.ReceiptHandle), "", "", nil)
			}
			if err != nil {
				failed = append(failed, map[string]any{"Id": e.Id, "SenderFault": true, "Code": "Failed", "Message": err.Error()})
				continue
			}
			res["Id"] = e.Id
			ok = append(ok, res)
		}
		out := map[string]any{"Successful": ok}
		if len(failed) > 0 {
			out["Failed"] = failed
		}
		return out, nil
	case "GetQueueAttributes":
		var st map[string]struct {
			Visible  int64 `json:"visible"`
			InFlight int64 `json:"inFlight"`
		}
		if err := s.queue(ctx, http.MethodGet, "/admin/stats", "", "", &st); err != nil {
			return nil, err
		}
		return map[string]any{"Attributes": map[string]string{"QueueArn": "arn:aws:sqs:" + service.RoleRegion + ":000000000000:" + name,
			"ApproximateNumberOfMessages":           strconv.FormatInt(st[name].Visible, 10),
			"ApproximateNumberOfMessagesNotVisible": strconv.FormatInt(st[name].InFlight, 10)}}, nil
	}
	return nil, awsErr("com.amazon.coral.service#UnknownOperationException", "sqs:"+op+" is not supported")
}
