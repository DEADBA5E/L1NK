package main

import (
	"io"
	"os"

	"github.com/DEADBA5E/L1NK/internal/command"
	"github.com/DEADBA5E/L1NK/provider/pb"
	"golang.org/x/tools/txtar"
)

func main() {
	os.Stdout.Write(txtar.Format(&txtar.Archive{Files: []txtar.File{
		{Data: []byte(command.New(io.Discard, io.Discard).Help()), Name: "cli.txt"},
		{Data: pb.Proto, Name: "provider.proto"},
	}}))
}
