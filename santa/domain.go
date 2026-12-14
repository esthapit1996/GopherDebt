package santa

import (
	"context"
	"errors"
	"net"
	"strings"
)

// EmailDomain is the part of an address after the last @, lowercase
func EmailDomain(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[at+1:]))
}

// CanReceiveMail reports whether a domain takes email: it has MX records, or none but an address
// (the implicit MX of RFC 5321). false with no error means it surely can't: the domain doesn't exist,
// or it says it takes no mail (a null MX, RFC 7505). An error means DNS couldn't tell (e.g. a timeout).
// This catches typos like gmial.com only when that domain doesn't exist; a typo in the part before
// the @ only shows as a bounce (Bounces).
func CanReceiveMail(ctx context.Context, domain string) (bool, error) {
	var dns_err *net.DNSError
	mxs, err := net.DefaultResolver.LookupMX(ctx, domain)
	switch {
	case err == nil && len(mxs) == 1 && strings.Trim(mxs[0].Host, ".") == "":
		return false, nil // null MX
	case err == nil && len(mxs) > 0:
		return true, nil
	case err != nil && !(errors.As(err, &dns_err) && dns_err.IsNotFound):
		return false, err
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, domain)
	switch {
	case err == nil:
		return len(addrs) > 0, nil
	case errors.As(err, &dns_err) && dns_err.IsNotFound:
		return false, nil
	}
	return false, err
}

// Big providers whose look-alike domains are mostly typos. Some look-alikes are registered and take
// mail (gmial.com, yandx.ru), so neither DNS nor a bounce catches them.
var known_domains = []string{
	"gmail.com", "googlemail.com", "yandex.ru", "yandex.com", "outlook.com", "hotmail.com",
	"live.com", "icloud.com", "yahoo.com", "proton.me", "protonmail.com", "gmx.de", "gmx.net",
}

// LikelyTypo returns the known provider domain that domain is one typo away from (a letter added,
// left out, changed or two swapped), or "" when there's none or domain is one of them
func LikelyTypo(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	for _, known := range known_domains {
		if domain == known {
			return ""
		}
	}
	for _, known := range known_domains {
		if typoDistance(domain, known) == 1 {
			return known
		}
	}
	return ""
}

// typoDistance is the edit distance counting a swap of two neighbours as one edit
func typoDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	d := make([][]int, len(x)+1)
	for i := range d {
		d[i] = make([]int, len(y)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(x); i++ {
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(x)][len(y)]
}
