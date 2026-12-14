//go:build ignore

// make_ico joins square PNG pictures into one Windows icon (make icon):
// go run make_ico.go out.ico 16.png 32.png …
package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"log"
	"os"
)

func main() {
	var dir, data bytes.Buffer
	files := os.Args[2:]
	binary.Write(&dir, binary.LittleEndian, [3]uint16{0, 1, uint16(len(files))})
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		c, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			log.Fatal(f, ": ", err)
		}
		side := byte(c.Width) // 256 is written as 0
		dir.Write([]byte{side, side, 0, 0})
		binary.Write(&dir, binary.LittleEndian, [2]uint16{1, 32}) // planes, bits per pixel
		binary.Write(&dir, binary.LittleEndian, [2]uint32{uint32(len(b)), uint32(6 + 16*len(files) + data.Len())})
		data.Write(b)
	}
	if err := os.WriteFile(os.Args[1], append(dir.Bytes(), data.Bytes()...), 0o644); err != nil {
		log.Fatal(err)
	}
}
