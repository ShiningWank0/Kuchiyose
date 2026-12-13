package web

import (
	"reflect"
	"testing"
)

func TestTate(t *testing.T) {
	r := func(s string) TateRun { return TateRun{Text: s} }
	u := func(s string) TateRun { return TateRun{Text: s, Up: true} }
	for in, want := range map[string][]TateRun{
		"":                 {},
		"北の森":              {r("北の森")},
		"なりたい! 1":          {r("なりたい"), u("!"), r(" "), u("1")},
		"第12巻":             {r("第"), u("12"), r("巻")},
		"第123巻":            {r("第123巻")},
		"本当に?!":            {r("本当に"), u("?!")},
		"えっ!!!":            {r("えっ"), u("!!"), u("!")},
		"10th anniversary": {r("10th anniversary")},
		"Vol.2":            {r("Vol.2")},
		"1.5 巻":            {r("1.5 巻")},
		"2巻と3巻":            {u("2"), r("巻と"), u("3"), r("巻")},
		"１２巻":              {r("１２巻")},
	} {
		got := Tate(in)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Tate(%q) = %v, want %v", in, got, want)
		}
	}
}
