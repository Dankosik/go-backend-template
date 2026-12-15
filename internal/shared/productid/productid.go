package productid

import "regexp"

var pattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func Valid(id string) bool { return pattern.MatchString(id) }
