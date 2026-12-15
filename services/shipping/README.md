# Shipping

Start with `just run-many shipping`. Send `POST /shipping` with `{"grams":1001,"zone":"remote"}`. Expect `{"fee_minor":725}`.

The first kilogram costs 250 minor units locally and 650 remotely. Each additional started kilogram costs 75. Accept integer weights of 1–30,000 grams and the exact zones `local` and `remote`. Invalid parcels return 400. The local demo calculates a fee without dispatching a parcel. Roll back the image and configuration together.
