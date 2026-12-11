// Package smartcrypto implements the Samsung SmartView 2014/2015 (H/J series)
// SPC PIN pairing cryptography and AES command encryption.
//
// Attribution: ported from kdschlosser/samsungctl (remote_encrypted, MIT License,
// Copyright (c) 2014 Lauri Niskanen) and eclair4151/SmartCrypto, which itself is a
// Python port of sectroyer's SamyGO SmartCrypto library.
package smartcrypto

import (
	"encoding/binary"
	"errors"
)

const samyGORounds = 3

var (
	sbox [256]byte
	t1   [256]uint32
	t2   [256]uint32
	t3   [256]uint32
	t4   [256]uint32
	rcon = [4]uint32{0x01, 0x02, 0x04, 0x08}
)

func init() {
	// GF(2^8) log/alog tables with polynomial 0x11b and generator 3 (standard Rijndael).
	var alog [256]byte
	var log [256]byte
	x := 1
	for i := 0; i < 256; i++ {
		alog[i] = byte(x)
		x = (x << 1) ^ x
		if x&0x100 != 0 {
			x ^= 0x11b
		}
	}
	for i := 1; i < 255; i++ {
		log[alog[i]] = byte(i)
	}
	mul := func(a, b byte) byte {
		if a == 0 || b == 0 {
			return 0
		}
		return alog[(int(log[a])+int(log[b]))%255]
	}

	// Standard Rijndael S-box via multiplicative inverse + affine transform.
	for i := 0; i < 256; i++ {
		var inv byte
		if i == 1 {
			inv = 1
		} else if i > 1 {
			inv = alog[255-int(log[i])]
		}
		b := inv ^ ((inv << 1) | (inv >> 7)) ^ ((inv << 2) | (inv >> 6)) ^
			((inv << 3) | (inv >> 5)) ^ ((inv << 4) | (inv >> 4)) ^ 0x63
		sbox[i] = b
	}

	// Precomputed MixColumns T-tables for encryption rounds.
	for i := 0; i < 256; i++ {
		s := sbox[i]
		s2 := mul(s, 2)
		s3 := mul(s, 3)
		t1[i] = uint32(s2)<<24 | uint32(s)<<16 | uint32(s)<<8 | uint32(s3)
		t2[i] = uint32(s3)<<24 | uint32(s2)<<16 | uint32(s)<<8 | uint32(s)
		t3[i] = uint32(s)<<24 | uint32(s3)<<16 | uint32(s2)<<8 | uint32(s)
		t4[i] = uint32(s)<<24 | uint32(s)<<16 | uint32(s3)<<8 | uint32(s2)
	}
}

// rijndael3Encrypt runs 3-round 128-bit Rijndael encryption (not standard 10-round AES-128).
// Samsung H/J TVs derive the command encryption key ctx by running SKPrimeHash[:16] through
// this reduced-round cipher with transKey.
func rijndael3Encrypt(key, block []byte) ([]byte, error) {
	if len(key) != 16 {
		return nil, errors.New("rijndael3: key must be 16 bytes")
	}
	if len(block) != 16 {
		return nil, errors.New("rijndael3: block must be 16 bytes")
	}

	var ke [samyGORounds + 1][4]uint32
	var tk [4]uint32
	for i := 0; i < 4; i++ {
		tk[i] = binary.BigEndian.Uint32(key[i*4 : i*4+4])
		ke[0][i] = tk[i]
	}

	for r := 1; r <= samyGORounds; r++ {
		tt := tk[3]
		tk[0] ^= uint32(sbox[(tt>>16)&0xff])<<24 ^
			uint32(sbox[(tt>>8)&0xff])<<16 ^
			uint32(sbox[tt&0xff])<<8 ^
			uint32(sbox[(tt>>24)&0xff]) ^
			(rcon[r-1] << 24)
		for i := 1; i < 4; i++ {
			tk[i] ^= tk[i-1]
		}
		ke[r] = tk
	}

	var t, a [4]uint32
	for i := 0; i < 4; i++ {
		t[i] = binary.BigEndian.Uint32(block[i*4:i*4+4]) ^ ke[0][i]
	}

	for r := 1; r < samyGORounds; r++ {
		for i := 0; i < 4; i++ {
			a[i] = (t1[(t[i]>>24)&0xff] ^
				t2[(t[(i+1)&3]>>16)&0xff] ^
				t3[(t[(i+2)&3]>>8)&0xff] ^
				t4[t[(i+3)&3]&0xff]) ^ ke[r][i]
		}
		t = a
	}

	out := make([]byte, 16)
	for i := 0; i < 4; i++ {
		tt := ke[samyGORounds][i]
		out[i*4+0] = sbox[(t[i]>>24)&0xff] ^ byte(tt>>24)
		out[i*4+1] = sbox[(t[(i+1)&3]>>16)&0xff] ^ byte(tt>>16)
		out[i*4+2] = sbox[(t[(i+2)&3]>>8)&0xff] ^ byte(tt>>8)
		out[i*4+3] = sbox[t[(i+3)&3]&0xff] ^ byte(tt)
	}
	return out, nil
}
