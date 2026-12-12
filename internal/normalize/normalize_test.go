package normalize

import "testing"

func TestSearch(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"ＯＮＥ　ＰＩＥＣＥ", "one piece"},         // 全角の英字と空白
		{"ﾜﾝﾋﾟｰｽ", "わんぴーす"},                // 半角カタカナ(濁点・半濁点もまとまる)
		{"ワンピース", "わんぴーす"},                 // カタカナ
		{"わんぴーす", "わんぴーす"},                 // ひらがなはそのまま
		{"ヴァイオリン", "ゔぁいおりん"},               // ヴ
		{"ヶ月", "ゖ月"},                       // 小さいケ
		{"いすゞ ヽヾ", "いすゞ ゝゞ"},               // 繰り返しの記号
		{"  進撃の\t巨人  ２ ", "進撃の 巨人 2"},      // 空白は 1 つに、前後は除く
		{"Ｈｅｌｌｏ， Ｗｏｒｌｄ！", "hello, world!"}, // 記号は残す
		{"①", "1"}, // NFKC
		{"", ""},
	} {
		if got := Search(tc.in); got != tc.want {
			t.Errorf("Search(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestKey(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"尾田 栄一郎", "尾田栄一郎"},
		{"尾田　栄一郎", "尾田栄一郎"},
		{"Tolkien, J. R. R.", "tolkienjrr"},
		{"・カタ・カナ・", "かたかな"},
	} {
		if got := Key(tc.in); got != tc.want {
			t.Errorf("Key(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSeriesKey(t *testing.T) {
	same := [][]string{
		{"ONE PIECE", "ＯＮＥ ＰＩＥＣＥ（新装版）", "one piece 愛蔵版", "One-Piece"},
		{"よつばと!", "ヨツバト！", "よつばと 特装版"},
		{"鋼の錬金術師", "鋼の錬金術師 完全版", "鋼の錬金術師【初回限定版】"},
		{"The Lord of the Rings", "the lord of the rings (deluxe edition)"},
		{"ワイド版 あずまんが大王", "あずまんが大王"},
	}
	for _, group := range same {
		want := SeriesKey(group[0])
		if want == "" {
			t.Fatalf("SeriesKey(%q) is empty", group[0])
		}
		for _, s := range group[1:] {
			if got := SeriesKey(s); got != want {
				t.Errorf("SeriesKey(%q) = %q, want %q (same as %q)", s, got, want, group[0])
			}
		}
	}
	if a, b := SeriesKey("鋼の錬金術師"), SeriesKey("鋼の錬金術師外伝"); a == b {
		t.Errorf("different series have the same key %q", a)
	}
	if got := SeriesKey(""); got != "" {
		t.Errorf("SeriesKey(\"\") = %q", got)
	}
	if got := SeriesKey("新装版"); got != "" {
		t.Errorf("SeriesKey(\"新装版\") = %q, want empty", got)
	}
}

func TestVolumeNumber(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"3", 3, true},
		{"３", 3, true},
		{"１２", 12, true},
		{"第3巻", 3, true},
		{"第１２巻", 12, true},
		{"3巻", 3, true},
		{"Vol.3", 3, true},
		{"vol. 10", 10, true},
		{"VOLUME 2", 2, true},
		{"No.5", 5, true},
		{"#7", 7, true},
		{"(4)", 4, true},
		{"（４）", 4, true},
		{" 0 ", 0, true},
		{"上", 0, false},
		{"下", 0, false},
		{"外伝", 0, false},
		{"上巻", 0, false},
		{"三", 0, false},
		{"3.5", 0, false},
		{"1-2", 0, false},
		{"", 0, false},
		{"1234567", 0, false},
		{"9999", 9999, true}, // MaxVolumeNumber
		{"10000", 0, false},  // 上限を超える番号は数字でない巻
		{"100000", 0, false},
		{"999999999999", 0, false},
	} {
		got, ok := VolumeNumber(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("VolumeNumber(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
