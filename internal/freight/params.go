package freight

// Every statutory figure the audit uses lives in this one file, each with the
// source it was read from. The tolerances and the e-way bill limit are the
// operator's to set under Settings; the GST rates are law and change only
// when the law does.

// GTA GST: three valid cases since 22 September 2025, when the 12% option
// ended. Source: GST Council FAQ, September 2025,
// https://gstcouncil.gov.in/sites/default/files/2025-09/faq.pdf (read for this
// tool through the Open MSME law check of 22 December 2026).
const GTARateChangeDate = "2025-09-22"

// OptionRateBP is the GST rate a bill must show for each transporter option.
var OptionRateBP = map[GSTOption]int64{
	OptRCM:  0,    // transporter has not opted in: bill charges no GST, the business customer pays 5% under reverse charge
	OptFC5:  500,  // transporter opted in and charges 5% itself, without input credit
	OptFC18: 1800, // transporter opted in and charges 18% itself, with full credit
}

// RCMRateBP is the rate the recipient pays to the government on a reverse
// charge GTA bill (same source).
const RCMRateBP = 500

// RetiredRateBP is the old 12% GTA option that ended on GTARateChangeDate.
const RetiredRateBP = 1200

// DefaultEwayLimitPaise: an e-way bill is needed when the consignment value
// including tax and cess is above Rs 50,000 (CGST Rule 138). States can set a
// different limit for movement inside the State, so this is a setting.
// https://www.taxmann.com/post/blog/e-way-bill-rules
const DefaultEwayLimitPaise = 50_000_00

// Source is one rule as shown in the interface and the README.
type Source struct {
	Rule     string `json:"rule"`
	Applies  string `json:"applies"`
	URL      string `json:"url"`
	Verified string `json:"verified"`
}

// Sources lists every rule the tool applies, for the Rules panel.
var Sources = []Source{
	{
		Rule:     "GTA GST: 5% under reverse charge (transporter not opted in), 5% charged by the transporter without credit, or 18% charged with full credit; 12% ended",
		Applies:  "Bills dated on or after 22 September 2025",
		URL:      "https://gstcouncil.gov.in/sites/default/files/2025-09/faq.pdf",
		Verified: "Open MSME law check, 22 December 2026",
	},
	{
		Rule:     "E-way bill needed when the consignment value including tax is above Rs 50,000 (CGST Rule 138); States may set a different intra-State limit",
		Applies:  "Warning only: the tool checks that an e-way bill number is recorded on the LR",
		URL:      "https://taxinformation.cbic.gov.in/content/html/tax_repository/gst/rules/cgst_rules/active/chapter16/rule138_v1.00.html",
		Verified: "Open MSME law check, 22 December 2026",
	},
	{
		Rule:     "E-way bill numbers grow from 12 to 14 digits from 1 January 2027: stored as text, never checked for length",
		Applies:  "All e-way bill numbers",
		URL:      "https://taxgst.in/e-way-bill-number-change-january-2027/",
		Verified: "One agent only (Open MSME law check, 22 December 2026)",
	},
	{
		Rule:     "Time of supply under reverse charge (CGST Act section 13(3)): the earlier of the date of payment and the date immediately following sixty days from the supplier's invoice",
		Applies:  "Reverse-charge note: GST on disputed freight still falls due after 60 days unless a credit note removes it",
		URL:      "https://taxinformation.cbic.gov.in/content/html/tax_repository/gst/acts/2017_CGST_act/active/chapter4/section13_v1.00.html",
		Verified: "Read on CBIC, 29 December 2026 (Open MSME review)",
	},
	{
		Rule:     "Contractor TDS, section 393(1) Table Sl. No. 6(i) of the Income-tax Act 2025 (old section 194C), codes 1023/1024: NOT computed by this tool",
		Applies:  "Payments from 1 April 2026; the statement is before TDS",
		URL:      "https://www.aubsp.com/income-tax-act-2025-section-393",
		Verified: "Open MSME law check, 22 December 2026",
	},
}

// DefaultSettings are the starting tolerances: none. A tolerance is a business
// choice, not a rule, so the tool starts strict and the statement stays DRAFT
// until the operator has confirmed them.
func DefaultSettings() Settings {
	return Settings{EwayLimitPaise: DefaultEwayLimitPaise, GSTTolerancePaise: 100}
}
