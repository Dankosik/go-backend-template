# Discounts

Start with `just run-many discounts`. Send `POST /discounts` with `{"subtotal_minor":50000}` to the printed HTTP address. Expect `{"discount_minor":2500}`.

Positive integer subtotals below 50,000 receive zero discount. Starting at 50,000 the rate is 5%, rising to 10% at 100,000. Division rounds down in minor units. Invalid amounts return 400. This local calculation has no storage or external dependencies. Roll back to the previous image and its configuration.
