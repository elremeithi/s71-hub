package main

import (
	"strings"
	"testing"
	"time"
)

func TestFindWords(t *testing.T) {
	const text = "Account number: 2045 118 776\nفاتورة الكهرباء والمياه\nCafé Müller, straße\fThe policy ends on ٣١/١٢/٢٠٢٧. الإيجار السنوي"
	low := foldText(text)
	for q, want := range map[string]bool{
		"account": true, "ACCOUNT number": true, "count": false, "2045118776": true, "118776": true, "كهرباء": true, "الكهرباء": true, "فاتوره": true, "فاتورة مياه": true,
		"cafe muller": true, "strasse": true, "31/12/2027": true, "ايجار": true, "إيجار": true, "الايجار": true, `"policy ends"`: true, `"ends policy"`: false, "gas": false, "": false,
	} {
		words := findWords(q)
		ok := len(words) > 0
		for i := range words {
			a, _ := words[i].at(low, 0)
			ok = ok && a >= 0
		}
		if ok != want {
			t.Errorf("%s: %v, not %v (%+v)", q, ok, want, words)
		}
	}
	for q, want := range map[string]bool{"acount": true, "accuont": true, "bccount": true, "zzcount": false, "polcy": true, "كهربا": true, "الكهربا": true, "pol": false, "ennds": true} {
		w := findWords(q)
		if a, _ := w[0].near(low); (a >= 0) != want {
			t.Errorf("near %s: %v, not %v", q, a >= 0, want)
		}
	}
	b, ok := bitOf(text, findWords("policy الايجار"), false)
	if !ok || !strings.Contains(b.Text, "The policy ends on") || strings.Contains(b.Text, "\f") {
		t.Errorf("piece: %+v", b)
	}
	r := []rune(b.Text)
	for i, want := range []string{"policy", "إيجار"} {
		if i >= len(b.Bold) || string(r[b.Bold[i][0]:b.Bold[i][1]]) != want {
			t.Errorf("bold %d of %+v isn't %s", i, b, want)
		}
	}
	if low, at := foldMap(text); len(at) != len(low)+1 || at[len(low)] != len(text) {
		t.Errorf("foldMap: %d places for %d bytes", len(at), len(low))
	}
}

func TestDocumentDates(t *testing.T) {
	for in, want := range map[string]string{
		"03/12/2026": "2026-12-03", "3.12.2026": "2026-12-03", "12/31/2026": "2026-12-31", "2026-12-03": "2026-12-03", "03-12-26": "2026-12-03", "٠٣/١٢/٢٠٢٦": "2026-12-03",
		"3rd of December 2026": "2026-12-03", "3 Dec 2026": "2026-12-03", "03-DEC-2026": "2026-12-03", "December 3, 2026": "2026-12-03", "12 JAN/JAN 2030": "2030-01-12", "٣١ أغسطس ٢٠٢٧": "2027-08-31",
		"31أغسطس .2027": "2027-08-31", "١ كانون الثاني ٢٠٢٧": "2027-01-01", "31/02/2026": "", "99/99/2026": "", "1/01/7177": "", "192.168.1.71": "", "14/14/2026": "", "28 may 2026": "2026-05-28",
	} {
		low, _ := foldMap(in)
		got := ""
		if d := dcDates(low); len(d) > 0 {
			got = d[0].day
		}
		if got != want {
			t.Errorf("%s: %q, not %q", in, got, want)
		}
	}
}

func TestGuessPaper(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, file, text string
		want             dcGuess
	}{
		{"bill", "Scan 2026-12-26 14.05.pdf", `Harbour Water & Power
                                    فاتورة الكهرباء والمياه

Account number: 2045 118 776
Bill date: 03/12/2026
Due date: 24/12/2026
 Electricity       الكهرباء    412.50
 Total amount due    المبلغ الإجمالي المستحق    AED 758.75
Please pay before the due date to keep your supply.`,
			dcGuess{"bill", "فاتورة الكهرباء والمياه, Harbour Water & Power", "Harbour Water & Power", "2045 118 776", "AED 758.75", "2026-12-03", "2026-12-24"}},
		{"warranty with a date", "IMG_2041.jpg", "Warranty certificate\nProduct: Washing machine WM-8KG-440\nSerial number: 7QX2-99183-KL\nPurchased: 14 March 2025\nSeller: Corner Home Appliances LLC\nThis appliance is covered against faults for 24 months.\nWarranty valid until 14 March 2027",
			dcGuess{"warranty", "Warranty certificate, Corner Home Appliances LLC", "Corner Home Appliances LLC", "7QX2-99183-KL", "", "2025-03-14", "2027-03-14"}},
		{"warranty with a time", "washing_machine.pdf", "Warranty card\nDate of purchase: 14/03/2025\nThis appliance is covered against faults for 24 months.",
			dcGuess{"warranty", "washing machine", "", "", "", "2025-03-14", "2027-03-14"}},
		{"arabic lease", "scan0001.pdf", "عقد إيجار\n\nتم الاتفاق في يوم الاثنين بتاريخ ٠١/٠٩/٢٠٢٦ بين المؤجر والمستأجر على تأجير الشقة رقم ١٢٠٤\nمدة العقد سنة واحدة تبدأ من ٠١/٠٩/٢٠٢٦ وتنتهي في ٣١ أغسطس ٢٠٢٧.\nقيمة الإيجار السنوي ٨٥٠٠٠ درهم تدفع على أربع دفعات.",
			dcGuess{"tenancy", "عقد إيجار", "", "", "AED 85000", "2026-09-01", "2027-08-31"}},
		{"passport", "20261226_101112.jpg", "PASSPORT\nDate of birth 12 AUG 1974\nDate of issue 16 APR 2022\nDate of expiry 15 APR 2032\nP<UTOERIKSSON<<ANNA<MARIA<<<<<<<<<<<<<<<<<<<\nL898902C36UTO7408122F1204159ZE184226B<<<<<10",
			dcGuess{"passport", "Passport", "", "L898902C3", "", "", "2012-04-15"}},
		{"card", "id.jpg", "Resident Identity Card\nI<UTOD231458907<<<<<<<<<<<<<<<\n7408122F1204159UTO<<<<<<<<<<<6\nERIKSSON<<ANNA<MARIA<<<<<<<<<<",
			dcGuess{"id", "id", "", "D23145890", "", "", "2012-04-15"}},
		{"card without its lines", "front.jpg", "United Emirates of Example\nIdentity Card\nID Number / رقم الهوية\n784-1990-1234567-1\nDate of Birth 01/02/1990\nIssuing Date 05/06/2025\nExpiry Date 04/06/2027",
			dcGuess{"id", "Identity Card", "", "", "", "2025-06-05", "2027-06-04"}},
		{"car", "scan.pdf", "Vehicle Licence   رخصة مركبة\nTraffic Plate No. 12345   Place of Issue\nIns. Exp.  01/03/2027    Reg. Date 02/02/2026\nExp. Date 01/02/2027",
			dcGuess{"car", "Vehicle Licence", "", "12345", "", "2026-02-02", "2027-02-01"}},
		{"insurance in columns", "doc1.pdf", "Falcon Example Insurance Company\nMotor insurance policy schedule\nPolicy No: P/01/2026/00012345\nIssue date     Expiry date\n01/02/2026     31/01/2027\nTotal premium AED 1,840.00",
			dcGuess{"insurance", "Motor insurance policy schedule, Falcon Example Insurance Company", "Falcon Example Insurance Company", "P/01/2026/00012345", "AED 1840.00", "2026-02-01", "2027-01-31"}},
		{"receipt", "20261201.jpg", "THE CORNER SHOP\nReceipt No 88123\n01/12/2026 18:22\nMilk 6.50\nBread 4.25\nTotal 10.75 AED\nCash 20.00\nThank you for shopping",
			dcGuess{"receipt", "Receipt", "", "88123", "AED 10.75", "2026-12-01", ""}},
		{"billing period isn't the day to pay", "x.pdf", "Tax Invoice\nInvoice No. INV-2026-0042\nBilling period 01/11/2026 to 30/11/2026\nInvoice date 02 December 2026\nPayment due by 16 December 2026\nTotal due USD 1,250.00",
			dcGuess{"bill", "x", "", "INV-2026-0042", "USD 1250.00", "2026-12-02", "2026-12-16"}},
		{"nothing", "holiday-ideas.txt", "Things to do\nBeach on 3 May 2026\nMuseum",
			dcGuess{"other", "holiday ideas", "", "", "", "2026-05-03", ""}},
		{"empty", "IMG_1.jpg", "", dcGuess{"other", "IMG_1", "", "", "", "", ""}},
	} {
		if got := guessPaper(c.text, c.file, nil, now); got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
	if g := guessPaper("Invoice\nharbour water & power\nAmount due AED 5.00", "a.pdf", []string{"Water", "Harbour Water & Power"}, now); g.Who != "Water" {
		t.Errorf("a name used before: %+v", g)
	}
	from := time.Now()
	guessPaper(strings.Repeat("Some words of a long contract between the parties, valid until 01/02/2027 and more\n", 2000), "a.pdf", nil, now)
	if d := time.Since(from); d > 5*time.Second {
		t.Errorf("a long paper takes %s", d)
	}
}
