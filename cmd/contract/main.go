package main

import (
	"os"

	"github.com/DEADBA5E/L1NK/provider/pb"
	"golang.org/x/tools/txtar"
)

func main() {
	os.Stdout.Write(txtar.Format(&txtar.Archive{Files: []txtar.File{{Data: pb.Proto, Name: "provider.proto"}}}))
}
