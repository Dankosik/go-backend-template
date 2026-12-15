package main

import (
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/services/shipping/internal/app"
)

func main() { bootstrap.Main(app.Run) }
