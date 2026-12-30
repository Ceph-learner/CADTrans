package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The persisted engine stays "paste" so 1.1.0 jobs can resume. Only the
// remaining entries are exported for the local agent. The retired clipboard
// endpoint must not accept partial replies or trigger generation.
type agentText struct {
	ID   int    `json:"id"`
	Text string `json:"s"`
}
type agentBatch struct {
	Tag   string      `json:"batch"`
	Items []agentText `json:"items"`
}
type agentResult struct {
	Batch string `json:"batch"`
	Items []struct {
		ID   *int   `json:"id"`
		Text string `json:"t"`
	} `json:"items"`
}

func parseAgentResult(raw []byte) (agentResult, error) {
	var result agentResult
	err := checkJSONFields(json.NewDecoder(bytes.NewReader(raw)), 0, map[string]bool{"batch": true, "items": true, "id": true, "t": true})
	if err != nil {
		return result, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&result); err != nil || dec.Decode(new(any)) != io.EOF || result.Batch == "" || len(result.Items) == 0 {
		return result, fmt.Errorf("译文文件缺少任务编号或译文")
	}
	return result, nil
}

func prepareAgentEdits(j *Job, b agentBatch, r agentResult, s Settings) (map[*Entry]Entry, error) {
	if r.Batch == "" || r.Batch != b.Tag || len(b.Items) == 0 {
		return nil, fmt.Errorf("任务不匹配或校对稿已变化。请重新交给助手，之前保存的译文仍在")
	}
	if len(r.Items) == 0 || len(r.Items) != len(b.Items) {
		return nil, fmt.Errorf("译文条数不符，请检查本次任务")
	}
	expected := map[int]bool{}
	for _, item := range b.Items {
		expected[item.ID] = true
	}
	index := map[int]*Entry{}
	for _, e := range j.Entries {
		if e != nil && expected[e.ID] {
			index[e.ID] = e
		}
	}
	edits := make(map[*Entry]Entry, len(r.Items))
	seen := make(map[int]bool, len(r.Items))
	// Return more than the first defect. An assistant can then correct the
	// drawing in one pass. Never include raw drawing text in the diagnostic.
	bad := 0
	var problems []string
	flag := func(id int, reason string) {
		bad++
		if len(problems) < 8 {
			problems = append(problems, fmt.Sprintf("ID %d %s", id, reason))
		}
	}
	for _, v := range r.Items {
		if v.ID == nil {
			return nil, fmt.Errorf("有一条译文缺少数字 id，请让助手补全")
		}
		e := index[*v.ID]
		if e == nil || strings.TrimSpace(e.Dst) != "" {
			return nil, fmt.Errorf("ID %d 不在本次待翻译清单中，请核对译文", *v.ID)
		}
		if seen[e.ID] {
			return nil, fmt.Errorf("ID %d 重复，本次尚未保存，请核对译文", *v.ID)
		}
		seen[e.ID] = true
		tr := strings.TrimSpace(v.Text)
		if tr == "" || strings.IndexFunc(v.Text, unicode.IsControl) >= 0 || strings.ContainsRune(tr, utf8.RuneError) || utf8.RuneCountInString(tr) > 32000 {
			flag(e.ID, "译文为空、过长、含换行或损坏字符")
			continue
		}
		candidate := *e
		candidate.AIWidth = 0
		j.setTransWithSettings(&candidate, tr, "本机助手", 0, "请人工校对助手译文", s)
		if reason := translationBlock(&candidate, false); reason != "" {
			summary, _, _ := strings.Cut(reason, "，")
			flag(e.ID, summary)
			continue
		}
		edits[e] = candidate
	}
	if bad > 0 {
		return nil, fmt.Errorf("发现 %d 条需要修正。%s。校对稿未改动", bad, strings.Join(problems, "，"))
	}
	return edits, nil
}

func fileTaskStageLocked(j *Job) {
	n := 0
	for _, e := range j.Entries {
		if e != nil && strings.TrimSpace(e.Dst) == "" {
			n++
		}
	}
	setReadyForReviewLocked(j)
	if n > 0 {
		j.Stage = fmt.Sprintf("还有 %d 条未填。点“继续助手任务”，或在这里手动补译", n)
		j.Progress = .5 + .45*float64(len(j.Entries)-n)/float64(len(j.Entries))
	}
}
