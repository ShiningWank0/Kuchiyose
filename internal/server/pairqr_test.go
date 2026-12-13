package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"rsc.io/qr"

	"kuchiyose/internal/identity"
)

func TestPairQRText(t *testing.T) {
	got := identity.PairQRText("https://books.example.com", "ABCDEFGHJKMNPQRSTVWX")
	if want := "kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX"; got != want {
		t.Fatalf("PairQRText = %q, want %q", got, want)
	}
}

// finderAt は、(x, y) を左上に 7×7 の位置合わせの印(外枠・白・3×3 の黒)があるかを返す。
func finderAt(rows []string, x, y int) bool {
	for dy := range 7 {
		for dx := range 7 {
			ring := max(abs(dx-3), abs(dy-3))
			want := byte('1')
			if ring == 2 {
				want = '0'
			}
			if rows[y+dy][x+dx] != want {
				return false
			}
		}
	}
	return true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func TestPairCodeResponseHasQR(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{method: http.MethodPost, target: "/api/pair/codes"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created pairCodeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	q := created.QR
	if q == nil {
		t.Fatal("no qr in the response")
	}
	// 中身は "kuchiyose-pair-v1 <オリジン> <コード>" で、誤り訂正は M。
	c, err := qr.Encode(identity.PairQRText(origin, created.Code), qr.M)
	if err != nil {
		t.Fatal(err)
	}
	if q.Size != c.Size || len(q.Rows) != q.Size || (q.Size-17)%4 != 0 {
		t.Fatalf("size = %d, rows = %d, want %d", q.Size, len(q.Rows), c.Size)
	}
	for y, row := range q.Rows {
		if len(row) != q.Size || strings.Trim(row, "01") != "" {
			t.Fatalf("row %d = %q", y, row)
		}
		for x := range q.Size {
			if (row[x] == '1') != c.Black(x, y) {
				t.Fatalf("module (%d, %d) differs from the encoder", x, y)
			}
		}
	}
	// 3 つの角に位置合わせの印がある(升目の向きと、余白を含めないことの確かめ)。
	end := q.Size - 7
	if !finderAt(q.Rows, 0, 0) || !finderAt(q.Rows, end, 0) || !finderAt(q.Rows, 0, end) || finderAt(q.Rows, end, end) {
		t.Fatal("finder patterns are not at three corners")
	}
}

// 長いオリジン(253 文字のホスト名とポート)でも QR コードにできる。
func TestEncodePairQRLongOrigin(t *testing.T) {
	host := strings.Repeat(strings.Repeat("a", 62)+".", 4) + "example"
	host = host[len(host)-253:]
	o, err := identity.NormalizeOrigin("https://" + strings.TrimLeft(host, ".-") + ":65535")
	if err != nil {
		t.Fatal(err)
	}
	q, err := encodePairQR(identity.PairQRText(o, "0123456789ABCDEFGHJK"))
	if err != nil {
		t.Fatal(err)
	}
	if q.Size < 21 || !slices.ContainsFunc(q.Rows, func(r string) bool { return strings.Contains(r, "1") }) {
		t.Fatalf("size = %d", q.Size)
	}
}

func TestSettingsFingerprintCaption(t *testing.T) {
	f := newFixture(t, origin)
	body := f.do(req{target: "/settings"}).Body.String()
	mustContain(t, body, `id="pair-qr"`, "サーバーの鍵が替わっていないかを確かめるときに使います。", `class="fingerprint num">SHA256:`)
	if strings.Contains(body, "APK に出る指紋") {
		t.Fatal("old fingerprint caption is still shown")
	}
}
