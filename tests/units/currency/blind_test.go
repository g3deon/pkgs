package currency_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

// blindOther is a fault of the blind tests' own module, to check that a currency fault
// is never confused with another code.
var blindOther = fault.Define(39901, fault.InvalidArgument, "Blind other")

// blindEntry is one constant as currency.txt lists it: the alphabetic code, the numeric
// code, the comment (the English name) and whether it is marked withdrawn.
type blindEntry struct {
	c         currency.Currency
	code      string
	numeric   int
	name      string
	withdrawn bool
}

// blindTable holds every constant of the documentation, in its order.
var blindTable = []blindEntry{
	{currency.ADP, "ADP", 20, "Andorran Peseta", true},
	{currency.AED, "AED", 784, "UAE Dirham", false},
	{currency.AFA, "AFA", 4, "Afghani", true},
	{currency.AFN, "AFN", 971, "Afghani", false},
	{currency.ALL, "ALL", 8, "Lek", false},
	{currency.AMD, "AMD", 51, "Armenian Dram", false},
	{currency.AOA, "AOA", 973, "Kwanza", false},
	{currency.AON, "AON", 24, "New Kwanza", true},
	{currency.AOR, "AOR", 982, "Kwanza Reajustado", true},
	{currency.ARS, "ARS", 32, "Argentine Peso", false},
	{currency.ATS, "ATS", 40, "Schilling", true},
	{currency.AUD, "AUD", 36, "Australian Dollar", false},
	{currency.AWG, "AWG", 533, "Aruban Florin", false},
	{currency.AYM, "AYM", 945, "Azerbaijan Manat", true},
	{currency.AZM, "AZM", 31, "Azerbaijanian Manat", true},
	{currency.AZN, "AZN", 944, "Azerbaijan Manat", false},
	{currency.BAD, "BAD", 70, "Dinar", true},
	{currency.BAM, "BAM", 977, "Convertible Mark", false},
	{currency.BBD, "BBD", 52, "Barbados Dollar", false},
	{currency.BDT, "BDT", 50, "Taka", false},
	{currency.BEC, "BEC", 993, "Convertible Franc", true},
	{currency.BEF, "BEF", 56, "Belgian Franc", true},
	{currency.BEL, "BEL", 992, "Financial Franc", true},
	{currency.BGL, "BGL", 100, "Lev", true},
	{currency.BGN, "BGN", 975, "Bulgarian Lev", true},
	{currency.BHD, "BHD", 48, "Bahraini Dinar", false},
	{currency.BIF, "BIF", 108, "Burundi Franc", false},
	{currency.BMD, "BMD", 60, "Bermudian Dollar", false},
	{currency.BND, "BND", 96, "Brunei Dollar", false},
	{currency.BOB, "BOB", 68, "Boliviano", false},
	{currency.BOV, "BOV", 984, "Mvdol", false},
	{currency.BRE, "BRE", 76, "Cruzeiro", true},
	{currency.BRL, "BRL", 986, "Brazilian Real", false},
	{currency.BRR, "BRR", 987, "Cruzeiro Real", true},
	{currency.BSD, "BSD", 44, "Bahamian Dollar", false},
	{currency.BTN, "BTN", 64, "Ngultrum", false},
	{currency.BWP, "BWP", 72, "Pula", false},
	{currency.BYB, "BYB", 112, "Belarusian Ruble", true},
	{currency.BYN, "BYN", 933, "Belarusian Ruble", false},
	{currency.BYR, "BYR", 974, "Belarusian Ruble", true},
	{currency.BZD, "BZD", 84, "Belize Dollar", false},
	{currency.CAD, "CAD", 124, "Canadian Dollar", false},
	{currency.CDF, "CDF", 976, "Congolese Franc", false},
	{currency.CHE, "CHE", 947, "WIR Euro", false},
	{currency.CHF, "CHF", 756, "Swiss Franc", false},
	{currency.CHW, "CHW", 948, "WIR Franc", false},
	{currency.CLF, "CLF", 990, "Unidad de Fomento", false},
	{currency.CLP, "CLP", 152, "Chilean Peso", false},
	{currency.CNY, "CNY", 156, "Yuan Renminbi", false},
	{currency.COP, "COP", 170, "Colombian Peso", false},
	{currency.COU, "COU", 970, "Unidad de Valor Real", false},
	{currency.CRC, "CRC", 188, "Costa Rican Colon", false},
	{currency.CSD, "CSD", 891, "Serbian Dinar", true},
	{currency.CSK, "CSK", 200, "Koruna", true},
	{currency.CUC, "CUC", 931, "Peso Convertible", true},
	{currency.CUP, "CUP", 192, "Cuban Peso", false},
	{currency.CVE, "CVE", 132, "Cabo Verde Escudo", false},
	{currency.CYP, "CYP", 196, "Cyprus Pound", true},
	{currency.CZK, "CZK", 203, "Czech Koruna", false},
	{currency.DDM, "DDM", 278, "Mark der DDR", true},
	{currency.DEM, "DEM", 276, "Deutsche Mark", true},
	{currency.DJF, "DJF", 262, "Djibouti Franc", false},
	{currency.DKK, "DKK", 208, "Danish Krone", false},
	{currency.DOP, "DOP", 214, "Dominican Peso", false},
	{currency.DZD, "DZD", 12, "Algerian Dinar", false},
	{currency.ECS, "ECS", 218, "Sucre", true},
	{currency.ECV, "ECV", 983, "Unidad de Valor Constante (UVC)", true},
	{currency.EEK, "EEK", 233, "Kroon", true},
	{currency.EGP, "EGP", 818, "Egyptian Pound", false},
	{currency.ERN, "ERN", 232, "Nakfa", false},
	{currency.ESA, "ESA", 996, "Spanish Peseta", true},
	{currency.ESB, "ESB", 995, "\"A\" Account (convertible Peseta Account)", true},
	{currency.ESP, "ESP", 724, "Spanish Peseta", true},
	{currency.ETB, "ETB", 230, "Ethiopian Birr", false},
	{currency.EUR, "EUR", 978, "Euro", false},
	{currency.FIM, "FIM", 246, "Markka", true},
	{currency.FJD, "FJD", 242, "Fiji Dollar", false},
	{currency.FKP, "FKP", 238, "Falkland Islands Pound", false},
	{currency.FRF, "FRF", 250, "French Franc", true},
	{currency.GBP, "GBP", 826, "Pound Sterling", false},
	{currency.GEK, "GEK", 268, "Georgian Coupon", true},
	{currency.GEL, "GEL", 981, "Lari", false},
	{currency.GHC, "GHC", 288, "Cedi", true},
	{currency.GHP, "GHP", 939, "Ghana Cedi", true},
	{currency.GHS, "GHS", 936, "Ghana Cedi", false},
	{currency.GIP, "GIP", 292, "Gibraltar Pound", false},
	{currency.GMD, "GMD", 270, "Dalasi", false},
	{currency.GNF, "GNF", 324, "Guinean Franc", false},
	{currency.GQE, "GQE", 226, "Ekwele", true},
	{currency.GRD, "GRD", 300, "Drachma", true},
	{currency.GTQ, "GTQ", 320, "Quetzal", false},
	{currency.GWP, "GWP", 624, "Guinea-Bissau Peso", true},
	{currency.GYD, "GYD", 328, "Guyana Dollar", false},
	{currency.HKD, "HKD", 344, "Hong Kong Dollar", false},
	{currency.HNL, "HNL", 340, "Lempira", false},
	{currency.HRK, "HRK", 191, "Kuna", true},
	{currency.HTG, "HTG", 332, "Gourde", false},
	{currency.HUF, "HUF", 348, "Forint", false},
	{currency.IDR, "IDR", 360, "Rupiah", false},
	{currency.IEP, "IEP", 372, "Irish Pound", true},
	{currency.ILS, "ILS", 376, "New Israeli Sheqel", false},
	{currency.INR, "INR", 356, "Indian Rupee", false},
	{currency.IQD, "IQD", 368, "Iraqi Dinar", false},
	{currency.IRR, "IRR", 364, "Iranian Rial", false},
	{currency.ISK, "ISK", 352, "Iceland Krona", false},
	{currency.ITL, "ITL", 380, "Italian Lira", true},
	{currency.JMD, "JMD", 388, "Jamaican Dollar", false},
	{currency.JOD, "JOD", 400, "Jordanian Dinar", false},
	{currency.JPY, "JPY", 392, "Yen", false},
	{currency.KES, "KES", 404, "Kenyan Shilling", false},
	{currency.KGS, "KGS", 417, "Som", false},
	{currency.KHR, "KHR", 116, "Riel", false},
	{currency.KMF, "KMF", 174, "Comorian Franc", false},
	{currency.KPW, "KPW", 408, "North Korean Won", false},
	{currency.KRW, "KRW", 410, "Won", false},
	{currency.KWD, "KWD", 414, "Kuwaiti Dinar", false},
	{currency.KYD, "KYD", 136, "Cayman Islands Dollar", false},
	{currency.KZT, "KZT", 398, "Tenge", false},
	{currency.LAK, "LAK", 418, "Lao Kip", false},
	{currency.LBP, "LBP", 422, "Lebanese Pound", false},
	{currency.LKR, "LKR", 144, "Sri Lanka Rupee", false},
	{currency.LRD, "LRD", 430, "Liberian Dollar", false},
	{currency.LSL, "LSL", 426, "Loti", false},
	{currency.LTL, "LTL", 440, "Lithuanian Litas", true},
	{currency.LUC, "LUC", 989, "Luxembourg Convertible Franc", true},
	{currency.LUF, "LUF", 442, "Luxembourg Franc", true},
	{currency.LUL, "LUL", 988, "Luxembourg Financial Franc", true},
	{currency.LVL, "LVL", 428, "Latvian Lats", true},
	{currency.LYD, "LYD", 434, "Libyan Dinar", false},
	{currency.MAD, "MAD", 504, "Moroccan Dirham", false},
	{currency.MDL, "MDL", 498, "Moldovan Leu", false},
	{currency.MGA, "MGA", 969, "Malagasy Ariary", false},
	{currency.MGF, "MGF", 450, "Malagasy Franc", true},
	{currency.MKD, "MKD", 807, "Denar", false},
	{currency.MLF, "MLF", 466, "Mali Franc", true},
	{currency.MMK, "MMK", 104, "Kyat", false},
	{currency.MNT, "MNT", 496, "Tugrik", false},
	{currency.MOP, "MOP", 446, "Pataca", false},
	{currency.MRO, "MRO", 478, "Ouguiya", true},
	{currency.MRU, "MRU", 929, "Ouguiya", false},
	{currency.MTL, "MTL", 470, "Maltese Lira", true},
	{currency.MUR, "MUR", 480, "Mauritius Rupee", false},
	{currency.MVR, "MVR", 462, "Rufiyaa", false},
	{currency.MWK, "MWK", 454, "Malawi Kwacha", false},
	{currency.MXN, "MXN", 484, "Mexican Peso", false},
	{currency.MXV, "MXV", 979, "Mexican Unidad de Inversion (UDI)", false},
	{currency.MYR, "MYR", 458, "Malaysian Ringgit", false},
	{currency.MZM, "MZM", 508, "Mozambique Metical", true},
	{currency.MZN, "MZN", 943, "Mozambique Metical", false},
	{currency.NAD, "NAD", 516, "Namibia Dollar", false},
	{currency.NGN, "NGN", 566, "Naira", false},
	{currency.NIO, "NIO", 558, "Cordoba Oro", false},
	{currency.NLG, "NLG", 528, "Netherlands Guilder", true},
	{currency.NOK, "NOK", 578, "Norwegian Krone", false},
	{currency.NPR, "NPR", 524, "Nepalese Rupee", false},
	{currency.NZD, "NZD", 554, "New Zealand Dollar", false},
	{currency.OMR, "OMR", 512, "Rial Omani", false},
	{currency.PAB, "PAB", 590, "Balboa", false},
	{currency.PEN, "PEN", 604, "Sol", false},
	{currency.PGK, "PGK", 598, "Kina", false},
	{currency.PHP, "PHP", 608, "Philippine Peso", false},
	{currency.PKR, "PKR", 586, "Pakistan Rupee", false},
	{currency.PLN, "PLN", 985, "Zloty", false},
	{currency.PLZ, "PLZ", 616, "Zloty", true},
	{currency.PTE, "PTE", 620, "Portuguese Escudo", true},
	{currency.PYG, "PYG", 600, "Guarani", false},
	{currency.QAR, "QAR", 634, "Qatari Rial", false},
	{currency.ROL, "ROL", 642, "Old Leu", true},
	{currency.RON, "RON", 946, "Romanian Leu", false},
	{currency.RSD, "RSD", 941, "Serbian Dinar", false},
	{currency.RUB, "RUB", 643, "Russian Ruble", false},
	{currency.RUR, "RUR", 810, "Russian Ruble", true},
	{currency.RWF, "RWF", 646, "Rwanda Franc", false},
	{currency.SAR, "SAR", 682, "Saudi Riyal", false},
	{currency.SBD, "SBD", 90, "Solomon Islands Dollar", false},
	{currency.SCR, "SCR", 690, "Seychelles Rupee", false},
	{currency.SDD, "SDD", 736, "Sudanese Dinar", true},
	{currency.SDG, "SDG", 938, "Sudanese Pound", false},
	{currency.SEK, "SEK", 752, "Swedish Krona", false},
	{currency.SGD, "SGD", 702, "Singapore Dollar", false},
	{currency.SHP, "SHP", 654, "Saint Helena Pound", false},
	{currency.SIT, "SIT", 705, "Tolar", true},
	{currency.SKK, "SKK", 703, "Slovak Koruna", true},
	{currency.SLE, "SLE", 925, "Leone", false},
	{currency.SLL, "SLL", 694, "Leone", true},
	{currency.SOS, "SOS", 706, "Somali Shilling", false},
	{currency.SRD, "SRD", 968, "Surinam Dollar", false},
	{currency.SRG, "SRG", 740, "Surinam Guilder", true},
	{currency.SSP, "SSP", 728, "South Sudanese Pound", false},
	{currency.STD, "STD", 678, "Dobra", true},
	{currency.STN, "STN", 930, "Dobra", false},
	{currency.SVC, "SVC", 222, "El Salvador Colon", false},
	{currency.SYP, "SYP", 760, "Syrian Pound", false},
	{currency.SZL, "SZL", 748, "Lilangeni", false},
	{currency.THB, "THB", 764, "Baht", false},
	{currency.TJR, "TJR", 762, "Tajik Ruble", true},
	{currency.TJS, "TJS", 972, "Somoni", false},
	{currency.TMM, "TMM", 795, "Turkmenistan Manat", true},
	{currency.TMT, "TMT", 934, "Turkmenistan New Manat", false},
	{currency.TND, "TND", 788, "Tunisian Dinar", false},
	{currency.TOP, "TOP", 776, "Pa’anga", false},
	{currency.TPE, "TPE", 626, "Timor Escudo", true},
	{currency.TRL, "TRL", 792, "Old Turkish Lira", true},
	{currency.TRY, "TRY", 949, "Turkish Lira", false},
	{currency.TTD, "TTD", 780, "Trinidad and Tobago Dollar", false},
	{currency.TWD, "TWD", 901, "New Taiwan Dollar", false},
	{currency.TZS, "TZS", 834, "Tanzanian Shilling", false},
	{currency.UAH, "UAH", 980, "Hryvnia", false},
	{currency.UAK, "UAK", 804, "Karbovanet", true},
	{currency.UGX, "UGX", 800, "Uganda Shilling", false},
	{currency.USD, "USD", 840, "US Dollar", false},
	{currency.USN, "USN", 997, "US Dollar (Next day)", false},
	{currency.USS, "USS", 998, "US Dollar (Same day)", true},
	{currency.UYI, "UYI", 940, "Uruguay Peso en Unidades Indexadas (UI)", false},
	{currency.UYU, "UYU", 858, "Peso Uruguayo", false},
	{currency.UYW, "UYW", 927, "Unidad Previsional", false},
	{currency.UZS, "UZS", 860, "Uzbekistan Sum", false},
	{currency.VEB, "VEB", 862, "Bolivar", true},
	{currency.VED, "VED", 926, "Bolívar Soberano", false},
	{currency.VEF, "VEF", 937, "Bolívar", true},
	{currency.VES, "VES", 928, "Bolívar Soberano", false},
	{currency.VND, "VND", 704, "Dong", false},
	{currency.VUV, "VUV", 548, "Vatu", false},
	{currency.WST, "WST", 882, "Tala", false},
	{currency.XAD, "XAD", 396, "Arab Accounting Dinar", false},
	{currency.XAF, "XAF", 950, "CFA Franc BEAC", false},
	{currency.XAG, "XAG", 961, "Silver", false},
	{currency.XAU, "XAU", 959, "Gold", false},
	{currency.XBA, "XBA", 955, "Bond Markets Unit European Composite Unit (EURCO)", false},
	{currency.XBB, "XBB", 956, "Bond Markets Unit European Monetary Unit (E.M.U.-6)", false},
	{currency.XBC, "XBC", 957, "Bond Markets Unit European Unit of Account 9 (E.U.A.-9)", false},
	{currency.XBD, "XBD", 958, "Bond Markets Unit European Unit of Account 17 (E.U.A.-17)", false},
	{currency.XCD, "XCD", 951, "East Caribbean Dollar", false},
	{currency.XCG, "XCG", 532, "Caribbean Guilder", false},
	{currency.XDR, "XDR", 960, "SDR (Special Drawing Right)", false},
	{currency.XEU, "XEU", 954, "European Currency Unit (E.C.U)", true},
	{currency.XOF, "XOF", 952, "CFA Franc BCEAO", false},
	{currency.XPD, "XPD", 964, "Palladium", false},
	{currency.XPF, "XPF", 953, "CFP Franc", false},
	{currency.XPT, "XPT", 962, "Platinum", false},
	{currency.XSU, "XSU", 994, "Sucre", false},
	{currency.XTS, "XTS", 963, "Codes specifically reserved for testing purposes", false},
	{currency.XUA, "XUA", 965, "ADB Unit of Account", false},
	{currency.XXX, "XXX", 999, "The codes assigned for transactions where no currency is involved", false},
	{currency.YDD, "YDD", 720, "Yemeni Dinar", true},
	{currency.YER, "YER", 886, "Yemeni Rial", false},
	{currency.YUN, "YUN", 890, "Yugoslavian Dinar", true},
	{currency.ZAL, "ZAL", 991, "Financial Rand", true},
	{currency.ZAR, "ZAR", 710, "Rand", false},
	{currency.ZMK, "ZMK", 894, "Zambian Kwacha", true},
	{currency.ZMW, "ZMW", 967, "Zambian Kwacha", false},
	{currency.ZRN, "ZRN", 180, "New Zaire", true},
	{currency.ZWD, "ZWD", 716, "Zimbabwe Dollar", true},
	{currency.ZWG, "ZWG", 924, "Zimbabwe Gold", false},
	{currency.ZWL, "ZWL", 932, "Zimbabwe Dollar", true},
	{currency.ZWN, "ZWN", 942, "Zimbabwe Dollar (new)", true},
	{currency.ZWR, "ZWR", 935, "Zimbabwe Dollar", true},
}

const (
	blindUnknownPrefix = "90301 Unknown currency"
	blindValuePrefix   = "90302 The currency value is not a known currency"
	blindStoredPrefix  = "90303 The stored currency is invalid"
)

// blindByNumeric indexes blindTable by numeric code.
func blindByNumeric() map[int]blindEntry {
	m := make(map[int]blindEntry, len(blindTable))
	for _, e := range blindTable {
		m[e.numeric] = e
	}
	return m
}

// blindByCode indexes blindTable by alphabetic code.
func blindByCode() map[string]blindEntry {
	m := make(map[string]blindEntry, len(blindTable))
	for _, e := range blindTable {
		m[e.code] = e
	}
	return m
}

// blindHasPair reports whether err's text holds the pair key=value.
func blindHasPair(err error, key, value string) bool {
	return strings.Contains(err.Error(), " "+key+"="+value)
}

// blindReason extracts the reason pair from err's text, matching it against the
// reasons the documentation lists.
func blindReason(err error, reasons ...string) string {
	for _, r := range reasons {
		if blindHasPair(err, "reason", r) {
			return r
		}
	}
	return ""
}

var blindStoredReasons = []string{"NULL", "Not an integer", "Out of range", "Not assigned", "Unsupported type"}
var blindUnknownReasons = []string{"Empty", "Not three letters", "Out of range", "Not assigned"}

func TestBlindDocTableIsConsistent(t *testing.T) {
	t.Parallel()
	if len(blindTable) != 257 {
		t.Fatalf("doc table has %d constants, want 257", len(blindTable))
	}
	seenNum := map[int]string{}
	for _, e := range blindTable {
		if int(e.c) != e.numeric {
			t.Errorf("%s = %d, doc says %d", e.code, int(e.c), e.numeric)
		}
		if prev, ok := seenNum[e.numeric]; ok {
			t.Errorf("numeric code %d used by %s and %s", e.numeric, prev, e.code)
		}
		seenNum[e.numeric] = e.code
		if e.numeric < 1 || e.numeric > 999 {
			t.Errorf("%s has numeric %d outside 1-999", e.code, e.numeric)
		}
	}
}

func TestBlindFaultCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		give         fault.Code
		wantNumber   int
		wantKind     fault.Code
		wantMessage  string
		wantExpected bool
	}{
		{"unknown currency", currency.ErrUnknownCurrency, 90301, fault.InvalidArgument, "Unknown currency", true},
		{"invalid value", currency.ErrInvalidValue, 90302, fault.Internal, "The currency value is not a known currency", false},
		{"invalid stored", currency.ErrInvalidStored, 90303, fault.Internal, "The stored currency is invalid", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Number() / 100; got != 903 {
				t.Errorf("module = %d, want 903", got)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
			if !tt.wantExpected && tt.give.Kind().Number() != 12 {
				t.Errorf("an Internal code must reach a client as 12, kind number is %d", tt.give.Kind().Number())
			}
		})
	}
}

func TestBlindDocExample(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	c, err := currency.Parse("DOP")
	minor, ok := c.MinorUnits()
	fmt.Fprintln(&out, c.Numeric(), c.Name(), err)
	fmt.Fprintln(&out, minor, ok)

	c, _ = currency.FromNumeric(392)
	minor, ok = c.MinorUnits()
	fmt.Fprintln(&out, c, minor, ok)

	body, _ := json.Marshal(struct {
		Currency currency.Currency `json:"currency"`
	}{currency.USD})
	fmt.Fprintln(&out, string(body))

	c, _ = currency.Parse("usd")
	fmt.Fprintln(&out, c)

	_, err = currency.Parse("US")
	fmt.Fprintln(&out, err)

	want := "214 Dominican Peso <nil>\n" +
		"2 true\n" +
		"JPY 0 true\n" +
		"{\"currency\":\"USD\"}\n" +
		"USD\n" +
		"90301 Unknown currency reason=Not three letters\n"
	if got := out.String(); got != want {
		t.Errorf("example output:\n%s\nwant:\n%s", got, want)
	}
}

func TestBlindTypeShape(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(currency.Currency(0))
	if typ.Kind() != reflect.Uint16 {
		t.Errorf("kind = %v, want uint16", typ.Kind())
	}
	if typ.Size() != 2 {
		t.Errorf("size = %d, want 2 bytes", typ.Size())
	}
	if currency.DOP != 214 {
		t.Errorf("DOP = %d, want 214", currency.DOP)
	}
	m := map[currency.Currency]string{currency.DOP: "a", currency.USD: "b"}
	c, _ := currency.Parse("DOP")
	if m[c] != "a" || c != currency.DOP {
		t.Errorf("a parsed DOP must compare with == and work as a map key")
	}

	var c0 currency.Currency
	var (
		_ fmt.Stringer             = c0
		_ encoding.TextMarshaler   = c0
		_ encoding.TextAppender    = c0
		_ encoding.TextUnmarshaler = &c0
		_ driver.Valuer            = c0
		_ sql.Scanner              = &c0
	)
}

func TestBlindEveryConstant(t *testing.T) {
	t.Parallel()
	for _, e := range blindTable {
		t.Run(e.code, func(t *testing.T) {
			t.Parallel()
			if !e.c.Valid() {
				t.Fatalf("Valid() = false for a constant of the table")
			}
			if got := e.c.Code(); got != e.code {
				t.Errorf("Code() = %q, want %q", got, e.code)
			}
			if got := e.c.String(); got != e.code {
				t.Errorf("String() = %q, want %q", got, e.code)
			}
			if got := e.c.Numeric(); got != e.numeric {
				t.Errorf("Numeric() = %d, want %d", got, e.numeric)
			}
			// Ambiguous: the doc lists each constant with a comment; Name is "ISO's English
			// name, such as "Dominican Peso"" and DOP's comment is exactly that, so the
			// comment is read as the name.
			if got := e.c.Name(); got != e.name {
				t.Errorf("Name() = %q, want %q", got, e.name)
			}
			if got := e.c.Withdrawn(); got != e.withdrawn {
				t.Errorf("Withdrawn() = %v, want %v", got, e.withdrawn)
			}
			if e.withdrawn {
				if minor, ok := e.c.MinorUnits(); minor != 0 || ok {
					t.Errorf("MinorUnits() = %d, %v for a withdrawn code, want 0, false", minor, ok)
				}
			}
			if minor, ok := e.c.MinorUnits(); !ok && minor != 0 {
				t.Errorf("MinorUnits() = %d, false; a false must come with 0", minor)
			}

			p, err := currency.Parse(e.code)
			if err != nil || p != e.c {
				t.Errorf("Parse(%q) = %v, %v; want %v, nil", e.code, p, err, e.c)
			}
			n, err := currency.FromNumeric(e.numeric)
			if err != nil || n != e.c {
				t.Errorf("FromNumeric(%d) = %v, %v; want %v, nil", e.numeric, n, err, e.c)
			}

			// Text round trip.
			text, err := e.c.MarshalText()
			if err != nil || string(text) != e.code {
				t.Errorf("MarshalText() = %q, %v", text, err)
			}
			var u currency.Currency
			if err := u.UnmarshalText(text); err != nil || u != e.c {
				t.Errorf("UnmarshalText(%q) = %v, %v", text, u, err)
			}

			// JSON round trip.
			body, err := json.Marshal(e.c)
			if err != nil || string(body) != `"`+e.code+`"` {
				t.Errorf("json.Marshal = %s, %v", body, err)
			}
			var j currency.Currency
			if err := json.Unmarshal(body, &j); err != nil || j != e.c {
				t.Errorf("json.Unmarshal(%s) = %v, %v", body, j, err)
			}

			// Database round trip.
			v, err := e.c.Value()
			if err != nil {
				t.Fatalf("Value() error = %v", err)
			}
			i, ok := v.(int64)
			if !ok || i != int64(e.numeric) {
				t.Errorf("Value() = %#v, want int64(%d)", v, e.numeric)
			}
			var s currency.Currency
			if err := s.Scan(v); err != nil || s != e.c {
				t.Errorf("Scan(Value()) = %v, %v", s, err)
			}
			var sb currency.Currency
			if err := sb.Scan([]byte(strconv.Itoa(e.numeric))); err != nil || sb != e.c {
				t.Errorf("Scan([]byte(%d)) = %v, %v", e.numeric, sb, err)
			}
			var ss currency.Currency
			if err := ss.Scan(strconv.Itoa(e.numeric)); err != nil || ss != e.c {
				t.Errorf("Scan(string %d) = %v, %v", e.numeric, ss, err)
			}
		})
	}
}

func TestBlindZeroValue(t *testing.T) {
	t.Parallel()
	var c currency.Currency
	if c.Valid() {
		t.Error("zero Valid() = true")
	}
	if got := c.Code(); got != "" {
		t.Errorf("zero Code() = %q, want \"\"", got)
	}
	if got := c.Name(); got != "" {
		t.Errorf("zero Name() = %q, want \"\"", got)
	}
	if got := c.Numeric(); got != 0 {
		t.Errorf("zero Numeric() = %d, want 0", got)
	}
	if got := c.String(); got != "Currency(0)" {
		t.Errorf("zero String() = %q, want Currency(0)", got)
	}
	if got := fmt.Sprintf("%s|%v", c, c); got != "Currency(0)|Currency(0)" {
		t.Errorf("fmt of zero = %q", got)
	}
	if minor, ok := c.MinorUnits(); minor != 0 || ok {
		t.Errorf("zero MinorUnits() = %d, %v; want 0, false", minor, ok)
	}
	// Ambiguous: the doc does not say what IsFund and Withdrawn answer for an invalid c;
	// a value that names no code is read as neither a fund nor a withdrawn code.
	if c.IsFund() {
		t.Error("zero IsFund() = true")
	}
	if c.Withdrawn() {
		t.Error("zero Withdrawn() = true")
	}
	if _, err := currency.FromNumeric(0); !fault.Is(err, currency.ErrUnknownCurrency) {
		t.Errorf("FromNumeric(0) error = %v, want 90301", err)
	}
}

func TestBlindInvalidValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give currency.Currency
	}{
		{"zero", 0},
		{"one, not assigned", 1},
		{"1000", 1000},
		{"max uint16", math.MaxUint16},
		{"534, between AWG and nothing", 534},
	}
	byNum := blindByNumeric()
	for _, tt := range tests {
		if _, ok := byNum[int(tt.give)]; ok {
			continue // only values outside the table
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			n := int(tt.give)
			if tt.give.Valid() {
				t.Errorf("Valid() = true for %d", n)
			}
			if tt.give.Code() != "" || tt.give.Name() != "" {
				t.Errorf("Code/Name = %q/%q, want empty", tt.give.Code(), tt.give.Name())
			}
			if got, want := tt.give.String(), fmt.Sprintf("Currency(%d)", n); got != want {
				t.Errorf("String() = %q, want %q", got, want)
			}
			if got := tt.give.Numeric(); got != n {
				t.Errorf("Numeric() = %d, want %d (the number held, even for an invalid c)", got, n)
			}
			if minor, ok := tt.give.MinorUnits(); minor != 0 || ok {
				t.Errorf("MinorUnits() = %d, %v; want 0, false", minor, ok)
			}
			if tt.give.IsFund() || tt.give.Withdrawn() {
				t.Errorf("IsFund/Withdrawn true for an invalid value")
			}
			wantText := fmt.Sprintf("%s numericCode=%d", blindValuePrefix, n)

			if _, err := tt.give.AppendText(nil); err == nil {
				t.Error("AppendText() error = nil")
			} else {
				blindCheckInvalidValue(t, "AppendText", err, wantText)
			}
			if _, err := tt.give.MarshalText(); err == nil {
				t.Error("MarshalText() error = nil")
			} else {
				blindCheckInvalidValue(t, "MarshalText", err, wantText)
			}
			if v, err := tt.give.Value(); err == nil {
				t.Errorf("Value() = %#v, nil; want ErrInvalidValue", v)
			} else {
				blindCheckInvalidValue(t, "Value", err, wantText)
			}
			if body, err := json.Marshal(struct {
				C currency.Currency `json:"c"`
			}{tt.give}); err == nil {
				t.Errorf("json.Marshal = %s, nil; want an error", body)
			} else if !fault.Is(err, currency.ErrInvalidValue) {
				t.Errorf("json.Marshal error %v does not hold 90302", err)
			}
		})
	}
}

func blindCheckInvalidValue(t *testing.T, op string, err error, want string) {
	t.Helper()
	if !fault.Is(err, currency.ErrInvalidValue) {
		t.Errorf("%s error %v is not 90302", op, err)
	}
	if fault.CodeOf(err) != currency.ErrInvalidValue {
		t.Errorf("%s CodeOf = %v, want 90302", op, fault.CodeOf(err))
	}
	if fault.Expected(err) {
		t.Errorf("%s error is Expected; ErrInvalidValue is the program's own mistake", op)
	}
	if fault.Is(err, fault.InvalidArgument) {
		t.Errorf("%s error matches InvalidArgument; it must never be a client's 400", op)
	}
	if !fault.Is(err, fault.Internal) {
		t.Errorf("%s error does not match Internal", op)
	}
	if err.Error() != want {
		t.Errorf("%s error = %q, want %q", op, err.Error(), want)
	}
}

func TestBlindParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       string
		wantErr    bool
		wantReason string
		want       currency.Currency
	}{
		{"DOP", "DOP", false, "", currency.DOP},
		{"USD", "USD", false, "", currency.USD},
		{"withdrawn ADP still reads", "ADP", false, "", currency.ADP},
		{"XCG holds 532", "XCG", false, "", currency.XCG},
		{"empty", "", true, "Empty", 0},
		{"lowercase", "usd", false, "", currency.USD},
		{"mixed case", "Usd", false, "", currency.USD},
		{"two letters", "US", true, "Not three letters", 0},
		{"one letter", "U", true, "Not three letters", 0},
		{"four letters", "USDD", true, "Not three letters", 0},
		{"leading space", " USD", true, "Not three letters", 0},
		{"trailing space", "USD ", true, "Not three letters", 0},
		{"trailing newline", "USD\n", true, "Not three letters", 0},
		{"digit", "U5D", true, "Not three letters", 0},
		{"numeric text", "214", true, "Not three letters", 0},
		{"non-ASCII uppercase", "ÜSD", true, "Not three letters", 0},
		{"three non-ASCII bytes", "\xc3\x9cS", true, "Not three letters", 0},
		{"NUL byte", "US\x00", true, "Not three letters", 0},
		{"punctuation", "US-", true, "Not three letters", 0},
		{"letter after Z", "US[", true, "Not three letters", 0},
		{"letter before A", "US@", true, "Not three letters", 0},
		{"not assigned", "QQQ", true, "Not assigned", 0},
		{"ANG gave 532 away", "ANG", true, "Not assigned", 0},
		{"AAA", "AAA", true, "Not assigned", 0},
		{"ZZZ", "ZZZ", true, "Not assigned", 0},
	}
	byCode := blindByCode()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.wantReason == "Not assigned" {
				if _, ok := byCode[tt.give]; ok {
					t.Skipf("%s is in the doc table", tt.give)
				}
			}
			got, err := currency.Parse(tt.give)
			if !tt.wantErr {
				if err != nil || got != tt.want {
					t.Fatalf("Parse(%q) = %v, %v; want %v, nil", tt.give, got, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Parse(%q) = %v, nil; want an error", tt.give, got)
			}
			blindCheckUnknown(t, err)
			// Parse gives only reason (numericCode comes from FromNumeric only), and never
			// the text given, so the whole text is fixed.
			want := blindUnknownPrefix + " reason=" + tt.wantReason
			if err.Error() != want {
				t.Errorf("Parse(%q) error = %q, want %q", tt.give, err.Error(), want)
			}
			if got != 0 {
				// Ambiguous: the doc does not name the Currency returned with an error; the
				// zero (no currency) is the most reasonable.
				t.Errorf("Parse(%q) returned %d with an error, want 0", tt.give, got)
			}
		})
	}
}

func blindCheckUnknown(t *testing.T, err error) {
	t.Helper()
	if !fault.Is(err, currency.ErrUnknownCurrency) {
		t.Errorf("error %v is not 90301", err)
	}
	if fault.CodeOf(err) != currency.ErrUnknownCurrency {
		t.Errorf("CodeOf = %v, want 90301", fault.CodeOf(err))
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("error does not match InvalidArgument")
	}
	if !fault.Expected(err) {
		t.Errorf("error is not Expected; a client caused it")
	}
	if fault.Is(err, blindOther) || fault.Is(err, currency.ErrInvalidValue) || fault.Is(err, currency.ErrInvalidStored) {
		t.Errorf("error %v matches another code", err)
	}
}

func TestBlindParseExhaustive(t *testing.T) {
	t.Parallel()
	byCode := blindByCode()
	found := 0
	var b [3]byte
	for x := byte('A'); x <= 'Z'; x++ {
		for y := byte('A'); y <= 'Z'; y++ {
			for z := byte('A'); z <= 'Z'; z++ {
				b = [3]byte{x, y, z}
				s := string(b[:])
				c, err := currency.Parse(s)
				e, inTable := byCode[s]
				switch {
				case inTable && (err != nil || c != e.c):
					t.Errorf("Parse(%q) = %v, %v; want %v", s, c, err, e.c)
				case !inTable && err == nil:
					t.Errorf("Parse(%q) = %v, nil; the doc lists no such constant", s, c)
				case !inTable && err.Error() != blindUnknownPrefix+" reason=Not assigned":
					t.Errorf("Parse(%q) error = %q, want reason=Not assigned", s, err.Error())
				case inTable:
					found++
				}
				if inTable {
					lower := strings.ToLower(s)
					if got, err := currency.Parse(lower); err != nil || got != e.c {
						t.Errorf("Parse(%q) = %v, %v, want %v, as Parse(%q) gave", lower, got, err, e.c, s)
					}
				}
			}
		}
	}
	if found != len(blindTable) {
		t.Errorf("found %d codes, want %d", found, len(blindTable))
	}
}

func TestBlindFromNumeric(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       int
		want       currency.Currency
		wantReason string // "" for success; "zero" accepts Out of range or Not assigned
	}{
		{"DOP", 214, currency.DOP, ""},
		{"JPY", 392, currency.JPY, ""},
		{"lowest assigned in doc, AFA", 4, currency.AFA, ""},
		{"XXX 999", 999, currency.XXX, ""},
		{"532 is XCG", 532, currency.XCG, ""},
		{"withdrawn ADP", 20, currency.ADP, ""},
		{"zero", 0, 0, "zero"},
		{"one", 1, 0, "Not assigned"},
		{"1000", 1000, 0, "Out of range"},
		{"minus one", -1, 0, "Out of range"},
		{"DOP plus 65536 must not wrap", 65536 + 214, 0, "Out of range"},
		{"DOP plus 2^32 must not wrap", 1<<32 + 214, 0, "Out of range"},
		{"max int", math.MaxInt, 0, "Out of range"},
		{"min int", math.MinInt, 0, "Out of range"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.FromNumeric(tt.give)
			if tt.wantReason == "" {
				if err != nil || got != tt.want {
					t.Fatalf("FromNumeric(%d) = %v, %v; want %v, nil", tt.give, got, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("FromNumeric(%d) = %v (%d), nil; want an error", tt.give, got, int(got))
			}
			blindCheckUnknown(t, err)
			reason := blindReason(err, blindUnknownReasons...)
			if tt.wantReason == "zero" {
				// Ambiguous: 0 is outside "1 to 999" and also never assigned; either reason is
				// accepted.
				if reason != "Out of range" && reason != "Not assigned" {
					t.Errorf("FromNumeric(0) error = %q, want reason Out of range or Not assigned", err)
				}
			} else if reason != tt.wantReason {
				t.Errorf("FromNumeric(%d) error = %q, want reason %s", tt.give, err, tt.wantReason)
			}
			if !blindHasPair(err, "numericCode", strconv.Itoa(tt.give)) {
				t.Errorf("FromNumeric(%d) error = %q, want pair numericCode=%d", tt.give, err, tt.give)
			}
		})
	}
}

func TestBlindFromNumericExhaustive(t *testing.T) {
	t.Parallel()
	byNum := blindByNumeric()
	for n := 1; n <= 999; n++ {
		c, err := currency.FromNumeric(n)
		e, ok := byNum[n]
		if ok {
			if err != nil || c != e.c {
				t.Errorf("FromNumeric(%d) = %v, %v; want %v", n, c, err, e.c)
			}
			continue
		}
		if err == nil {
			t.Errorf("FromNumeric(%d) = %v, nil; no constant has that number", n, c)
			continue
		}
		if !blindHasPair(err, "reason", "Not assigned") || !blindHasPair(err, "numericCode", strconv.Itoa(n)) {
			t.Errorf("FromNumeric(%d) error = %q, want reason=Not assigned numericCode=%d", n, err, n)
		}
		if currency.Currency(n).Valid() {
			t.Errorf("Currency(%d).Valid() = true, no constant has that number", n)
		}
	}
}

func TestBlindMinorUnits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		give      currency.Currency
		wantMinor int
		wantOK    bool
	}{
		{"DOP", currency.DOP, 2, true},
		{"JPY", currency.JPY, 0, true},
		{"XAU, none given", currency.XAU, 0, false},
		{"XDR, none given", currency.XDR, 0, false},
		{"withdrawn ADP", currency.ADP, 0, false},
		{"withdrawn ESP", currency.ESP, 0, false},
		{"invalid", 1000, 0, false},
		{"zero", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			minor, ok := tt.give.MinorUnits()
			if minor != tt.wantMinor || ok != tt.wantOK {
				t.Errorf("MinorUnits() = %d, %v; want %d, %v", minor, ok, tt.wantMinor, tt.wantOK)
			}
		})
	}
}

func TestBlindIsFundAndWithdrawn(t *testing.T) {
	t.Parallel()
	for _, c := range []currency.Currency{currency.BOV, currency.CLF, currency.USN} {
		if !c.IsFund() {
			t.Errorf("%s.IsFund() = false, the doc names it a fund", c)
		}
		if c.Withdrawn() {
			t.Errorf("%s.Withdrawn() = true", c)
		}
	}
	// Withdrawn codes read through every entry point.
	for _, e := range blindTable {
		if !e.withdrawn {
			continue
		}
		if !e.c.Valid() {
			t.Errorf("withdrawn %s is not Valid; a stored withdrawn code must still read", e.code)
		}
		var s currency.Currency
		if err := s.Scan(int64(e.numeric)); err != nil || s != e.c {
			t.Errorf("Scan(%d) = %v, %v for withdrawn %s", e.numeric, s, err, e.code)
		}
	}
}

func TestBlindAppendText(t *testing.T) {
	t.Parallel()
	got, err := currency.DOP.AppendText([]byte("x:"))
	if err != nil || string(got) != "x:DOP" {
		t.Errorf("AppendText(x:) = %q, %v; want x:DOP", got, err)
	}
	got, err = currency.USD.AppendText(nil)
	if err != nil || string(got) != "USD" {
		t.Errorf("AppendText(nil) = %q, %v; want USD", got, err)
	}
	buf := make([]byte, 0, 8)
	got, err = currency.EUR.AppendText(buf)
	if err != nil || string(got) != "EUR" {
		t.Errorf("AppendText(cap 8) = %q, %v", got, err)
	}
	if &got[:1][0] != &buf[:1][0] {
		t.Errorf("AppendText did not append into b, which had room")
	}
}

func TestBlindMarshalTextIsNewSlice(t *testing.T) {
	t.Parallel()
	a, err := currency.DOP.MarshalText()
	if err != nil {
		t.Fatal(err)
	}
	a[0] = 'X'
	b, err := currency.DOP.MarshalText()
	if err != nil || string(b) != "DOP" {
		t.Errorf("after changing a returned slice, MarshalText() = %q, %v", b, err)
	}
	if got := currency.DOP.Code(); got != "DOP" {
		t.Errorf("after changing a returned slice, Code() = %q", got)
	}
}

func TestBlindUnmarshalText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       []byte
		wantReason string
		want       currency.Currency
	}{
		{"DOP", []byte("DOP"), "", currency.DOP},
		{"withdrawn", []byte("ADP"), "", currency.ADP},
		{"nil", nil, "Empty", 0},
		{"empty", []byte{}, "Empty", 0},
		{"lowercase", []byte("usd"), "", currency.USD},
		{"quoted", []byte(`"USD"`), "Not three letters", 0},
		{"not assigned", []byte("QQQ"), "Not assigned", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := currency.EUR
			err := c.UnmarshalText(tt.give)
			if tt.wantReason == "" {
				if err != nil || c != tt.want {
					t.Fatalf("UnmarshalText(%q) -> %v, %v; want %v", tt.give, c, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("UnmarshalText(%q) -> %v, nil; want an error", tt.give, c)
			}
			blindCheckUnknown(t, err)
			if want := blindUnknownPrefix + " reason=" + tt.wantReason; err.Error() != want {
				t.Errorf("error = %q, want %q", err.Error(), want)
			}
			if c != currency.EUR {
				t.Errorf("*c = %v after a refused text, want it kept as EUR", c)
			}
		})
	}
}

func TestBlindUnmarshalTextDoesNotKeepBytes(t *testing.T) {
	t.Parallel()
	b := []byte("DOP")
	var c currency.Currency
	if err := c.UnmarshalText(b); err != nil {
		t.Fatal(err)
	}
	copy(b, "USD")
	if c != currency.DOP || c.Code() != "DOP" {
		t.Errorf("after reusing the buffer, c = %v (%q)", c, c.Code())
	}
}

type blindDoc struct {
	Currency currency.Currency `json:"currency"`
}

func TestBlindJSON(t *testing.T) {
	t.Parallel()
	t.Run("marshal", func(t *testing.T) {
		t.Parallel()
		body, err := json.Marshal(blindDoc{currency.USD})
		if err != nil || string(body) != `{"currency":"USD"}` {
			t.Errorf("Marshal = %s, %v", body, err)
		}
	})
	t.Run("marshal zero fails", func(t *testing.T) {
		t.Parallel()
		body, err := json.Marshal(blindDoc{})
		if err == nil {
			t.Fatalf("Marshal of the zero value = %s, nil; a forgotten currency must fail", body)
		}
		if !fault.Is(err, currency.ErrInvalidValue) {
			t.Errorf("error %v does not hold 90302", err)
		}
		if strings.Contains(string(body), `""`) {
			t.Errorf("body holds \"\": %s", body)
		}
	})
	t.Run("unmarshal", func(t *testing.T) {
		t.Parallel()
		var d blindDoc
		if err := json.Unmarshal([]byte(`{"currency":"DOP"}`), &d); err != nil || d.Currency != currency.DOP {
			t.Errorf("Unmarshal = %v, %v", d.Currency, err)
		}
	})
	t.Run("unmarshal refused text keeps value", func(t *testing.T) {
		t.Parallel()
		d := blindDoc{currency.EUR}
		err := json.Unmarshal([]byte(`{"currency":"us1"}`), &d)
		if err == nil {
			t.Fatal("Unmarshal of \"us1\" = nil error")
		}
		if !fault.Is(err, currency.ErrUnknownCurrency) {
			t.Errorf("error %v does not hold 90301", err)
		}
		if strings.Contains(err.Error(), "us1") {
			t.Errorf("error %q holds the text given", err)
		}
		if d.Currency != currency.EUR {
			t.Errorf("value = %v, want EUR kept", d.Currency)
		}
	})
	t.Run("unmarshal empty string", func(t *testing.T) {
		t.Parallel()
		d := blindDoc{currency.EUR}
		err := json.Unmarshal([]byte(`{"currency":""}`), &d)
		if err == nil || !fault.Is(err, currency.ErrUnknownCurrency) || !blindHasPair(err, "reason", "Empty") {
			t.Errorf("Unmarshal of \"\" error = %v, want 90301 reason=Empty", err)
		}
		if d.Currency != currency.EUR {
			t.Errorf("value = %v, want EUR kept", d.Currency)
		}
	})
	t.Run("unmarshal number is a type error", func(t *testing.T) {
		t.Parallel()
		d := blindDoc{currency.EUR}
		err := json.Unmarshal([]byte(`{"currency":214}`), &d)
		var typeErr *json.UnmarshalTypeError
		if !errors.As(err, &typeErr) {
			t.Errorf("Unmarshal of a number error = %v (%T), want *json.UnmarshalTypeError", err, err)
		}
		if d.Currency != currency.EUR {
			t.Errorf("value = %v, want EUR kept", d.Currency)
		}
	})
	t.Run("unmarshal null keeps value", func(t *testing.T) {
		t.Parallel()
		// Ambiguous: the doc says nothing of JSON null; encoding/json treats null as a no-op
		// for a non-pointer text unmarshaler, and *c keeps its value.
		d := blindDoc{currency.EUR}
		if err := json.Unmarshal([]byte(`{"currency":null}`), &d); err != nil {
			t.Errorf("Unmarshal of null error = %v", err)
		}
		if d.Currency != currency.EUR {
			t.Errorf("value = %v, want EUR kept", d.Currency)
		}
	})
	t.Run("map key", func(t *testing.T) {
		t.Parallel()
		body, err := json.Marshal(map[currency.Currency]int{currency.DOP: 1, currency.USD: 2})
		if err != nil || string(body) != `{"DOP":1,"USD":2}` {
			t.Errorf("Marshal map = %s, %v", body, err)
		}
		var m map[currency.Currency]int
		if err := json.Unmarshal([]byte(`{"DOP":1,"JPY":3}`), &m); err != nil || m[currency.DOP] != 1 || m[currency.JPY] != 3 || len(m) != 2 {
			t.Errorf("Unmarshal map = %v, %v", m, err)
		}
		if _, err := json.Marshal(map[currency.Currency]int{0: 1}); err == nil {
			t.Error("Marshal of a map with the zero key = nil error")
		}
		m = nil
		if err := json.Unmarshal([]byte(`{"dop":1}`), &m); err != nil || m[currency.DOP] != 1 || len(m) != 1 {
			t.Errorf("Unmarshal of a map with key \"dop\" = %v, %v, want map[DOP:1]", m, err)
		}
	})
}

func TestBlindScan(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       any
		want       currency.Currency
		wantReason string // "" for success; "zero" accepts Out of range or Not assigned; "long" accepts Not an integer or Out of range
		wantNum    string // numericCode pair expected, if any
		wantType   string
	}{
		{"int64", int64(214), currency.DOP, "", "", ""},
		{"bytes", []byte("214"), currency.DOP, "", "", ""},
		{"string", "214", currency.DOP, "", "", ""},
		{"one digit", "8", currency.ALL, "", "", ""},
		{"two digits", []byte("12"), currency.DZD, "", "", ""},
		{"withdrawn int64", int64(20), currency.ADP, "", "", ""},
		// Ambiguous: "one to three ASCII digits" includes leading zeros, so "008" is 8.
		{"leading zeros", "008", currency.ALL, "", "", ""},
		{"null", nil, 0, "NULL", "", ""},
		{"int64 zero", int64(0), 0, "zero", "0", ""},
		{"int64 not assigned", int64(1), 0, "Not assigned", "1", ""},
		{"int64 1000", int64(1000), 0, "Out of range", "1000", ""},
		{"int64 negative", int64(-1), 0, "Out of range", "-1", ""},
		{"int64 wraps to DOP in uint16", int64(65536 + 214), 0, "Out of range", "65750", ""},
		{"int64 wraps to DOP in uint32", int64(1<<32 + 214), 0, "Out of range", "4294967510", ""},
		{"int64 max", int64(math.MaxInt64), 0, "Out of range", "9223372036854775807", ""},
		{"string not assigned", "1", 0, "Not assigned", "1", ""},
		{"string zero", "0", 0, "zero", "0", ""},
		{"string triple zero", []byte("000"), 0, "zero", "0", ""},
		{"empty string", "", 0, "Not an integer", "", ""},
		{"empty bytes", []byte{}, 0, "Not an integer", "", ""},
		{"letters", "DOP", 0, "Not an integer", "", ""},
		{"negative text", "-1", 0, "Not an integer", "", ""},
		{"plus sign", "+12", 0, "Not an integer", "", ""},
		{"space", " 12", 0, "Not an integer", "", ""},
		{"decimal", "2.1", 0, "Not an integer", "", ""},
		{"non-ASCII digit", "２14", 0, "Not an integer", "", ""},
		{"four digits", "1000", 0, "long", "", ""},
		{"many digits", "99999999999999999999999", 0, "long", "", ""},
		{"float64", float64(214), 0, "Unsupported type", "", "float64"},
		{"int", int(214), 0, "Unsupported type", "", "int"},
		{"int32", int32(214), 0, "Unsupported type", "", "int32"},
		{"uint16", uint16(214), 0, "Unsupported type", "", "uint16"},
		{"bool", true, 0, "Unsupported type", "", "bool"},
		{"currency itself", currency.DOP, 0, "Unsupported type", "", "currency.Currency"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := currency.EUR
			err := c.Scan(tt.give)
			if tt.wantReason == "" {
				if err != nil || c != tt.want {
					t.Fatalf("Scan(%#v) -> %v, %v; want %v", tt.give, c, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Scan(%#v) -> %v (%d), nil; want an error", tt.give, c, int(c))
			}
			if c != currency.EUR {
				t.Errorf("*c = %v after a refused row, want EUR kept", c)
			}
			if !fault.Is(err, currency.ErrInvalidStored) || fault.CodeOf(err) != currency.ErrInvalidStored {
				t.Errorf("error %v is not 90303", err)
			}
			if fault.Expected(err) || fault.Is(err, fault.InvalidArgument) {
				t.Errorf("error %v is the client's; a row is the program's own data", err)
			}
			if fault.Is(err, currency.ErrUnknownCurrency) || fault.Is(err, blindOther) {
				t.Errorf("error %v matches another code", err)
			}
			if !strings.HasPrefix(err.Error(), blindStoredPrefix+" ") {
				t.Errorf("error = %q, want prefix %q", err, blindStoredPrefix)
			}
			reason := blindReason(err, blindStoredReasons...)
			switch tt.wantReason {
			case "zero":
				// Ambiguous: 0 is both outside 1-999 and never assigned.
				if reason != "Out of range" && reason != "Not assigned" {
					t.Errorf("error = %q, want reason Out of range or Not assigned", err)
				}
			case "long":
				// Ambiguous: more than three digits is not "one to three ASCII digits"; either
				// reason is accepted, but never the text read.
				if reason != "Not an integer" && reason != "Out of range" {
					t.Errorf("error = %q, want reason Not an integer or Out of range", err)
				}
				if s, ok := tt.give.(string); ok && len(s) > 4 && strings.Contains(err.Error(), s) {
					t.Errorf("error %q holds the text read", err)
				}
			default:
				if reason != tt.wantReason {
					t.Errorf("error = %q, want reason %s", err, tt.wantReason)
				}
			}
			switch reason {
			case "Out of range", "Not assigned":
				if tt.wantNum != "" && !blindHasPair(err, "numericCode", tt.wantNum) {
					t.Errorf("error = %q, want numericCode=%s", err, tt.wantNum)
				}
				if !strings.Contains(err.Error(), " numericCode=") {
					t.Errorf("error = %q, want a numericCode pair", err)
				}
			case "Unsupported type":
				// Ambiguous: the type pair's spelling is not given; %T is the most likely.
				if !blindHasPair(err, "type", tt.wantType) {
					t.Errorf("error = %q, want type=%s", err, tt.wantType)
				}
				if strings.Contains(err.Error(), "214") {
					t.Errorf("error %q holds the value read", err)
				}
			case "NULL", "Not an integer":
				if want := blindStoredPrefix + " reason=" + reason; err.Error() != want {
					t.Errorf("error = %q, want exactly %q (no other pair, no text read)", err, want)
				}
			}
		})
	}
}

func TestBlindScanNull(t *testing.T) {
	t.Parallel()
	var n sql.Null[currency.Currency]
	n.V = currency.EUR
	n.Valid = true
	if err := n.Scan(nil); err != nil || n.Valid {
		t.Errorf("Null.Scan(nil) -> valid %v, %v; want invalid, nil", n.Valid, err)
	}
	if err := n.Scan(int64(214)); err != nil || !n.Valid || n.V != currency.DOP {
		t.Errorf("Null.Scan(214) -> %v %v, %v", n.V, n.Valid, err)
	}
	if err := n.Scan(int64(1000)); err == nil || !fault.Is(err, currency.ErrInvalidStored) {
		t.Errorf("Null.Scan(1000) error = %v, want 90303", err)
	}

	v, err := sql.Null[currency.Currency]{}.Value()
	if err != nil || v != nil {
		t.Errorf("invalid Null.Value() = %#v, %v; want nil, nil", v, err)
	}
	v, err = sql.Null[currency.Currency]{V: currency.DOP, Valid: true}.Value()
	if err != nil || v != int64(214) {
		t.Errorf("Null{DOP}.Value() = %#v, %v; want int64(214)", v, err)
	}
}

func TestBlindValue(t *testing.T) {
	t.Parallel()
	v, err := currency.DOP.Value()
	if err != nil {
		t.Fatal(err)
	}
	if reflect.TypeOf(v) != reflect.TypeOf(int64(0)) || v.(int64) != 214 {
		t.Errorf("Value() = %#v (%T), want int64(214)", v, v)
	}
	if !driver.IsValue(v) {
		t.Errorf("Value() = %#v is not a driver.Value", v)
	}
	v, err = currency.ADP.Value()
	if err != nil || v != int64(20) {
		t.Errorf("withdrawn ADP Value() = %#v, %v", v, err)
	}
}

func TestBlindConcurrentUse(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, e := range blindTable {
				if e.c.Code() != e.code || e.c.Name() != e.name {
					t.Errorf("concurrent lookup of %s failed", e.code)
					return
				}
				e.c.MinorUnits()
				e.c.IsFund()
				_, _ = e.c.MarshalText()
				_, _ = e.c.Value()
				if c, err := currency.Parse(e.code); err != nil || c != e.c {
					t.Errorf("concurrent Parse(%s) failed", e.code)
					return
				}
				var s currency.Currency
				if err := s.Scan(int64(e.numeric)); err != nil || s != e.c {
					t.Errorf("concurrent Scan(%d) failed", e.numeric)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// The allocation tests are not parallel: testing.AllocsPerRun counts the whole process.

// Package-level, so that a subtest run alone (-run 'TestBlindNoAllocationOnHit/Parse$') does not
// depend on the others, and so the compiler cannot drop the calls.
var (
	blindSink     currency.Currency
	blindSinkStr  string
	blindSinkInt  int
	blindSinkBool bool
	blindSinkB    []byte
)

func TestBlindNoAllocationOnHit(t *testing.T) {
	c := currency.DOP
	buf := make([]byte, 0, 16)
	text := []byte("DOP")
	var src any = int64(214)
	tests := []struct {
		name string
		give func()
	}{
		{"Code", func() { blindSinkStr = c.Code() }},
		{"Name", func() { blindSinkStr = c.Name() }},
		{"MinorUnits", func() { blindSinkInt, blindSinkBool = c.MinorUnits() }},
		{"Valid", func() { blindSinkBool = c.Valid() }},
		{"IsFund", func() { blindSinkBool = c.IsFund() }},
		{"Withdrawn", func() { blindSinkBool = c.Withdrawn() }},
		{"Numeric", func() { blindSinkInt = c.Numeric() }},
		{"String", func() { blindSinkStr = c.String() }},
		{"FromNumeric", func() { blindSink, _ = currency.FromNumeric(214) }},
		// Ambiguous: the doc promises no allocation for a table hit by number; Parse's hit
		// is read the same way, since a parsed code becomes that number.
		{"Parse", func() { blindSink, _ = currency.Parse("DOP") }},
		// UnmarshalText's bytes "are never copied into a string".
		{"UnmarshalText", func() { _ = blindSink.UnmarshalText(text) }},
		{"AppendText with room", func() { blindSinkB, _ = c.AppendText(buf[:0]) }},
		// Ambiguous: Scan of an int64 is a table hit by number.
		{"Scan int64", func() { _ = blindSink.Scan(src) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(200, tt.give); got != 0 {
				t.Errorf("%s allocates %v times per call on a hit, want 0", tt.name, got)
			}
		})
	}
}

// blindASCIIUpper is s in uppercase when it is exactly three ASCII letters in any case, and "" (a key
// no code has) otherwise.
func blindASCIIUpper(s string) string {
	if len(s) != 3 {
		return ""
	}
	var b [3]byte
	for i := 0; i < 3; i++ {
		switch x := s[i]; {
		case 'A' <= x && x <= 'Z':
			b[i] = x
		case 'a' <= x && x <= 'z':
			b[i] = x - 'a' + 'A'
		default:
			return ""
		}
	}
	return string(b[:])
}

func FuzzBlindParse(f *testing.F) {
	for _, s := range []string{"", "DOP", "usd", "Usd", "uSD", "QQQ", "ANG", "ÜSD", "USDD", "A", "  ", "ſEK", "ıSK"} {
		f.Add(s)
	}
	allowed := map[string]bool{}
	for _, r := range []string{"Empty", "Not three letters", "Not assigned"} {
		allowed[blindUnknownPrefix+" reason="+r] = true
	}
	byCode := blindByCode()
	f.Fuzz(func(t *testing.T, s string) {
		c, err := currency.Parse(s)
		// The key is s folded to uppercase by hand, and only when s is three ASCII letters: strings.ToUpper
		// would also fold "ſEK" to "SEK" and "ıSK" to "ISK", codes of the table that must stay refused.
		key := blindASCIIUpper(s)
		e, inTable := byCode[key]
		if err == nil {
			if !inTable || c != e.c || c.Code() != key {
				t.Fatalf("Parse(%q) = %v, nil; not a code of the table", s, c)
			}
			return
		}
		if inTable {
			t.Fatalf("Parse(%q) error %v; it is in the table", s, err)
		}
		if !allowed[err.Error()] {
			t.Fatalf("Parse(%q) error = %q; must be one of the fixed texts", s, err)
		}
		var u currency.Currency = currency.EUR
		uerr := u.UnmarshalText([]byte(s))
		if uerr == nil || uerr.Error() != err.Error() || u != currency.EUR {
			t.Fatalf("UnmarshalText(%q) = %v, %v; want Parse's error and EUR kept", s, u, uerr)
		}
	})
}

func FuzzBlindFromNumeric(f *testing.F) {
	for _, n := range []int{0, 1, 214, 999, 1000, -1, 65750, math.MaxInt} {
		f.Add(n)
	}
	byNum := blindByNumeric()
	f.Fuzz(func(t *testing.T, n int) {
		c, err := currency.FromNumeric(n)
		e, inTable := byNum[n]
		if err == nil {
			if !inTable || c != e.c || c.Numeric() != n {
				t.Fatalf("FromNumeric(%d) = %v, nil; not in the table", n, c)
			}
			return
		}
		if inTable {
			t.Fatalf("FromNumeric(%d) error %v; it is in the table", n, err)
		}
		if !fault.Is(err, currency.ErrUnknownCurrency) || !blindHasPair(err, "numericCode", strconv.Itoa(n)) {
			t.Fatalf("FromNumeric(%d) error = %q", n, err)
		}
		if n > 999 || n < 0 {
			if !blindHasPair(err, "reason", "Out of range") {
				t.Fatalf("FromNumeric(%d) error = %q, want Out of range", n, err)
			}
		}
	})
}

func FuzzBlindScanText(f *testing.F) {
	for _, s := range []string{"", "214", "8", "008", "1000", "-1", "abc", "21 ", "0"} {
		f.Add(s)
	}
	byNum := blindByNumeric()
	notInteger := blindStoredPrefix + " reason=Not an integer"
	f.Fuzz(func(t *testing.T, s string) {
		digits := len(s) >= 1
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				digits = false
			}
		}
		for _, src := range []any{s, []byte(s)} {
			c := currency.EUR
			err := c.Scan(src)
			if err == nil {
				n, convErr := strconv.Atoi(s)
				if !digits || len(s) > 3 || convErr != nil {
					t.Fatalf("Scan(%q) = %v, nil; not one to three ASCII digits", s, c)
				}
				if e, ok := byNum[n]; !ok || c != e.c {
					t.Fatalf("Scan(%q) = %v, nil; not in the table", s, c)
				}
				continue
			}
			if c != currency.EUR {
				t.Fatalf("Scan(%q) changed *c to %v on refusal", s, c)
			}
			if !fault.Is(err, currency.ErrInvalidStored) {
				t.Fatalf("Scan(%q) error = %v, want 90303", s, err)
			}
			if !digits && err.Error() != notInteger {
				t.Fatalf("Scan(%q) error = %q, want %q", s, err, notInteger)
			}
			if digits && len(s) <= 3 {
				n, _ := strconv.Atoi(s)
				if _, ok := byNum[n]; ok {
					t.Fatalf("Scan(%q) refused a code of the table: %v", s, err)
				}
			}
		}
	})
}
