package domain

import "errors"

var ErrParcel = errors.New("unsupported parcel")

func Fee(grams int64, zone string) (int64, error) {
	if grams < 1 || grams > 30_000 {
		return 0, ErrParcel
	}
	base := int64(250)
	switch zone {
	case "local":
	case "remote":
		base += 400
	default:
		return 0, ErrParcel
	}
	return base + ((grams-1)/1000)*75, nil
}
