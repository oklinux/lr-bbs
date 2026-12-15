package render

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// 用真实老帖正文量一下渲染开销，别拿小字符串自欺。
func BenchmarkBBCodeReal(b *testing.B) {
	f, err := os.Open("/tmp/sample.jsonl")
	if err != nil {
		b.Skip("没有样本文件")
	}
	defer f.Close()
	var bodies []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if s, ok := m["firstpost_body"].(string); ok && s != "" {
			bodies = append(bodies, s)
		}
	}
	if len(bodies) == 0 {
		b.Skip("样本里没有正文")
	}
	total := 0
	for _, s := range bodies {
		total += len(s)
	}
	b.Logf("样本 %d 条，平均 %d 字节", len(bodies), total/len(bodies))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		BBCode(bodies[i%len(bodies)])
	}
}
