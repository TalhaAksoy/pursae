package server

import (
	"html/template"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Money helpers: wc_get_price_decimals(), wc_format_decimal(), wc_price() and wc_round_tax_total().
// Amounts are float64 like WooCommerce's, rounded to the store's decimals where WooCommerce rounds.

// gooRound rounds half away from zero to dp decimals (round() in PHP). Like PHP it first rounds the
// scaled value to 15 significant digits, so an amount whose binary form sits just under the half
// (1.005 is 1.00499999999999989…) rounds the way it is written: round(1.005, 2) is 1.01, not 1.00.
func gooRound(v float64, dp int) float64 {
	p := math.Pow(10, float64(dp))
	x := v * p
	if pre, err := strconv.ParseFloat(strconv.FormatFloat(x, 'g', 15, 64), 64); err == nil && !math.IsInf(pre, 0) {
		x = pre
	}
	r := math.Round(x) / p
	if r == 0 {
		return 0 // no negative zero
	}
	return r
}

// gooDecimals is wc_get_price_decimals().
func (s *Server) gooDecimals() int {
	d := s.gooOptInt("price_num_decimals")
	if d < 0 {
		return 0
	}
	return d
}

// gooCurrency is get_woocommerce_currency().
func (s *Server) gooCurrency() string {
	if c := s.gooOptString("currency"); c != "" {
		return c
	}
	return "USD"
}

// gooParseAmount reads a price typed in the admin or a form, "" → nil. The store's decimal separator
// is the decimal point; the other of "." and "," is read as thousands grouping only where it groups
// (1,234.50 or 1.234,50) and otherwise as the decimal point the customer meant: with "." as the
// separator, "12,50" is 12.50, not 1250 (wc_format_decimal() would drop the comma).
func (s *Server) gooParseAmount(v string) *float64 {
	return gooParseAmountSep(v, s.gooOptString("price_decimal_sep"), s.gooOptString("price_thousand_sep"))
}

// gooParseAmountSep is gooParseAmount with explicit separators.
func gooParseAmountSep(v, dec, thousand string) *float64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	if dec == "" {
		dec = "."
	}
	// Spaces (and a space-like thousands separator) only group digits.
	v = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", "'", "").Replace(v)
	if thousand != "" && thousand != "." && thousand != "," {
		v = strings.ReplaceAll(v, thousand, "")
	}
	if dec != "." && dec != "," {
		v = strings.ReplaceAll(v, dec, ".") // an unusual separator: the only decimal mark
	} else {
		other := ","
		if dec == "," {
			other = "."
		}
		neg := strings.HasPrefix(v, "-")
		body := strings.TrimPrefix(v, "-")
		intPart, frac, hasDec := strings.Cut(body, dec)
		if hasDec && strings.Contains(frac, dec) {
			return nil // two decimal marks
		}
		if strings.Contains(intPart, other) {
			groups := strings.Split(intPart, other)
			grouping := len(groups[0]) >= 1 && len(groups[0]) <= 3
			for _, g := range groups[1:] {
				grouping = grouping && len(g) == 3
			}
			switch {
			case grouping:
				intPart = strings.Join(groups, "")
			case !hasDec && len(groups) == 2:
				intPart, frac, hasDec = groups[0], groups[1], true // "12,50": the other mark as the decimal point
			default:
				return nil
			}
		}
		if strings.Contains(frac, other) {
			return nil
		}
		v = intPart
		if hasDec {
			v += "." + frac
		}
		if neg {
			v = "-" + v
		}
	}
	for _, r := range v {
		if (r < '0' || r > '9') && r != '.' && r != '-' && r != '+' {
			return nil
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// gooPriceSepEntities are the entity spellings of a space a store may keep as its thousand
// separator: upstream stores the separator as the entity on purpose and many stores type it that
// way. gooSepText leaves them alone, so they stay in the price as written.
var gooPriceSepEntities = map[string]bool{
	"&nbsp;": true, "&#160;": true, "&#xa0;": true,
	"&thinsp;": true, "&#8201;": true, "&#x2009;": true,
	"&#8239;": true, "&#x202f;": true,
}

// gooPriceSepValid reports whether v may be stored as price_thousand_sep: no separator at all, one
// of the entity spellings of a space, or a grouping mark of at most three characters out of space,
// U+00A0, U+2009, U+202F, ".", "," and an apostrophe. gooParseAmountSep reads every typed amount
// with these separators and gooNumberFormat prints them inside every price, so a digit, a sign or a
// markup character must not be one.
func gooPriceSepValid(v string) bool {
	if v == "" || gooPriceSepEntities[v] {
		return true
	}
	if utf8.RuneCountInString(v) > 3 {
		return false
	}
	for _, r := range v {
		switch r {
		case ' ', '\u00a0', '\u2009', '\u202f', '.', ',', '\'':
		default:
			return false
		}
	}
	return true
}

// gooPriceDecimalSepValid reports whether v may be stored as price_decimal_sep: a non-empty
// gooPriceSepValid value without the characters gooParseAmountSep deletes before it maps the decimal
// separator (ASCII space, U+00A0, U+202F and an apostrophe). Such a decimal separator is read as
// grouping, so 1234<U+00A0>50 would be 123450 instead of 1234.50, and an empty one prints 10.50 as
// 1050 because gooNumberFormat has nothing to put between the digits and the fraction. The entity
// spellings are refused here as well: gooParseAmountSep does not decode them.
func gooPriceDecimalSepValid(v string) bool {
	return v != "" && !gooPriceSepEntities[v] && gooPriceSepValid(v) && !strings.ContainsAny(v, " \u00a0\u202f'")
}

// gooPriceSepValueValid is the separator rule of the setting with the (unprefixed) field id.
func gooPriceSepValueValid(id, v string) bool {
	if id == "price_decimal_sep" {
		return gooPriceDecimalSepValid(v)
	}
	return gooPriceSepValid(v)
}

// gooPriceSepMsg is the settings-form message for a refused separator, naming the field and the
// characters it may contain.
func gooPriceSepMsg(id string) string {
	if id == "price_decimal_sep" {
		return `The decimal separator may only contain up to three of: ".", "," or thin space (U+2009).`
	}
	return `The thousand separator may only contain up to three of: space, non-breaking space, thin space, narrow no-break space, ".", "," or an apostrophe, or be empty; a space may also be written as an HTML entity such as &nbsp;.`
}

// gooFormatDecimal is wc_format_decimal(): a plain "1234.50" string with dp decimals (dp < 0 trims zeros).
func gooFormatDecimal(v float64, dp int) string {
	if dp < 0 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(gooRound(v, dp), 'f', dp, 64)
}

// gooSepText escapes a plain price for markup: entities such as &nbsp; stay (they are how a
// non-breaking separator is written), the markup characters are escaped. The plain-text formatter
// does not use it: e-mails, PDFs and CSV carry the separators as stored.
func gooSepText(v string) string {
	return strings.NewReplacer("<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;").Replace(v)
}

// gooNumberFormat is number_format() with the store's separators: plain text.
func (s *Server) gooNumberFormat(v float64, dp int) string {
	neg := v < 0
	str := strconv.FormatFloat(math.Abs(gooRound(v, dp)), 'f', dp, 64)
	intPart, frac, _ := strings.Cut(str, ".")
	ts := s.gooOptString("price_thousand_sep")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(ts)
		}
		b.WriteRune(r)
	}
	out := b.String()
	if dp > 0 {
		out += s.gooOptString("price_decimal_sep") + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// gooPriceFormat is get_woocommerce_price_format() for the currency position option.
func (s *Server) gooPriceFormat() string {
	switch s.gooOptString("currency_pos") {
	case "right":
		return "%2$s%1$s"
	case "left_space":
		return "%1$s&nbsp;%2$s"
	case "right_space":
		return "%2$s&nbsp;%1$s"
	}
	return "%1$s%2$s"
}

// gooPrice is wc_price(): <span class="woocommerce-Price-amount amount"><bdi>…</bdi></span>.
func (s *Server) gooPrice(v float64) template.HTML {
	return s.gooPriceIn(v, s.gooCurrency())
}

// gooPriceIn is wc_price() with an explicit currency (orders keep theirs).
func (s *Server) gooPriceIn(v float64, currency string) template.HTML {
	neg := v < 0
	num := gooSepText(s.gooNumberFormat(math.Abs(v), s.gooDecimals()))
	sym := `<span class="woocommerce-Price-currencySymbol">` + gooCurrencySymbol(currency) + `</span>`
	f := s.gooPriceFormat()
	f = strings.Replace(f, "%1$s", sym, 1)
	f = strings.Replace(f, "%2$s", num, 1)
	if neg {
		f = "-" + f
	}
	return template.HTML(`<span class="woocommerce-Price-amount amount"><bdi>` + f + `</bdi></span>`)
}

// gooPricePlain is the price as text (e-mails' plain parts, CSV exports, REST "formatted" strings).
func (s *Server) gooPricePlain(v float64, currency string) string {
	num := s.gooNumberFormat(math.Abs(v), s.gooDecimals())
	sym := strings.ReplaceAll(gooCurrencySymbol(currency), "&nbsp;", " ")
	f := strings.NewReplacer("&nbsp;", " ").Replace(s.gooPriceFormat())
	f = strings.Replace(f, "%1$s", sym, 1)
	f = strings.Replace(f, "%2$s", num, 1)
	if v < 0 {
		f = "-" + f
	}
	return f
}

// gooMinorUnits converts an amount to integer minor units (the Store API's prices).
func (s *Server) gooMinorUnits(v float64) string {
	return strconv.FormatInt(int64(math.Round(v*math.Pow(10, float64(s.gooDecimals())))), 10)
}
