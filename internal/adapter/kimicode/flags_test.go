package kimicode

import (
	"testing"

	"github.com/710leo/tokendot/internal/model"
)

func TestPromptHasPath(t *testing.T) {
	for _, c := range []struct {
		prompt string
		want   bool
	}{
		{"look at internal/store please", true},
		{"check /etc/hosts", true},
		{"修改main.go里的函数", true},
		{`look in C:\repo\web`, true},
		{`cd D:\work`, true},
		{`打开C:\Users\me看看`, true},
		{"look in C:/repo/web", true},
		{`C:\PROGRA~1\Git`, true},
		{`copy it to \\server\share`, true},
		{`看下\\fs01\team\docs里的东西`, true},
		{`C:\repo\web 报错`, true},
		{"see https://example.com/docs/page", false},
		{"deadline 2026/11/19", false},
		{`print "Error:\n" and "key:\t"`, false},
		{`simplify \frac{a}{b} + \sqrt{x}`, false},
		{`match \d+\.\d+ or \w+\s*`, false},
		{`use \ to escape`, false},
		{"go build \\\n  ./cmd", false},
		{`a \\\alpha\beta`, false},
		{`format D:\ please`, false},
		{`C:\2026\11`, false},
	} {
		if got := promptFlags(c.prompt, false)&model.PromptHasPath != 0; got != c.want {
			t.Errorf("%q: has path = %v, want %v", c.prompt, got, c.want)
		}
	}
	for _, prompt := range []string{`C:\repo\web 报错`, `\\server\share 打不开`} {
		if promptFlags(prompt, false)&model.PromptIsCommand != 0 {
			t.Errorf("%q is taken for a command", prompt)
		}
	}
}
