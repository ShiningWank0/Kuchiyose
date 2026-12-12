package isbn

import (
	"errors"
	"testing"
)

func TestValidEAN13(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"9780306406157", true},
		{"9780306406158", false}, // チェックディジット違い
		{"9784003101018", true},
		{"9791000000008", true},
		{"978030640615", false},   // 12 桁
		{"97803064061570", false}, // 14 桁
		{"978030640615X", false},  // 数字でない
		{"", false},
	} {
		if got := ValidEAN13(tc.in); got != tc.want {
			t.Errorf("ValidEAN13(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Kind
	}{
		{"9780306406157", KindBook},
		{"9791000000008", KindBook},
		{"4910000000008", KindMagazine},
		{"1920000000000", KindBookJAN},
		{"1910000000001", KindBookJAN},
		{"4500000000001", KindOther},
		{"9780306406150", KindInvalid},
		{"978-0306406157", KindInvalid}, // バーコードの値は整えない
	} {
		if got := Classify(tc.in); got != tc.want {
			t.Errorf("Classify(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestISBN10(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"0306406152", true},
		{"080442957X", true}, // チェックディジットが X
		{"0804429570", false},
		{"0306406153", false},
		{"030640615", false},
		{"X306406152", false},
	} {
		if got := ValidISBN10(tc.in); got != tc.want {
			t.Errorf("ValidISBN10(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct{ in, want string }{
		{"0306406152", "9780306406157"},
		{"080442957X", "9780804429573"},
		{"4062748681", "9784062748681"},
	} {
		got, err := ToISBN13(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ToISBN13(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := ToISBN13("0306406153"); !errors.Is(err, ErrChecksum) {
		t.Errorf("bad check digit: err = %v", err)
	}
	if _, err := ToISBN13("03064061X2"); !errors.Is(err, ErrFormat) {
		t.Errorf("X in the middle: err = %v", err)
	}
}

func TestClean(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"978-4-00-310101-8", "9784003101018"},
		{" 978 4003 101018 ", "9784003101018"},
		{"９７８−４−００−３１０１０１−８", "9784003101018"}, // 全角の数字とマイナス
		{"978ー4ー00", "978400"},                 // 長音
		{"0-8044-2957-x", "080442957X"},
		{"０８０４４２９５７ｘ", "080442957X"},
		{"ISBN978", "ISBN978"}, // 他の文字は残す
	} {
		if got := Clean(tc.in); got != tc.want {
			t.Errorf("Clean(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    string
		wantErr error
	}{
		{"9784003101018", "9784003101018", nil},
		{"978-4-00-310101-8", "9784003101018", nil},
		{"０-３０６-４０６１５-２", "9780306406157", nil}, // 全角の ISBN-10
		{"080442957x", "9780804429573", nil},
		{"9791000000008", "9791000000008", nil},
		{"9784003101019", "", ErrChecksum},
		{"0306406153", "", ErrChecksum},
		{"4910000000008", "", ErrMagazine},
		{"1920000000000", "", ErrSecondRow},
		{"1910000000001", "", ErrSecondRow},
		{"4500000000001", "", ErrNotBook},
		{"97840031010", "", ErrFormat},
		{"ISBN 9784003101018", "", ErrFormat},
		{"", "", ErrFormat},
	} {
		got, err := Parse(tc.in)
		if got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("Parse(%q) = %q, %v; want %q, %v", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestIsJapanese(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"9784003101018", true},
		{"9780306406157", false},
		{"9791000000008", false},
		{"9784", false},
	} {
		if got := IsJapanese(tc.in); got != tc.want {
			t.Errorf("IsJapanese(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
