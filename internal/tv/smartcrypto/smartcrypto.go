package smartcrypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Samsung SmartView 2014/2015 SPC Diffie-Hellman and whitebox constants
// from kdschlosser/samsungctl (MIT) / eclair4151/SmartCrypto (SamyGO).
const (
	publicKeyHex = "2cb12bb2cbf7cec713c0fff7b59ae68a96784ae517f41d259a45d20556177c0ff" +
		"e951ca60ec03a990c9412619d1bee30adc7773088c5721664cffcedacf6d251c" +
		"b4b76e2fd7aef09b3ae9f9496ac8d94ed2b262eee37291c8b237e880cc7c021f" +
		"b1be0881f3d0bffa4234d3b8e6a61530c00473ce169c025f47fcc001d9b8051"

	privateKeyHex = "2fd6334713816fae018cdee4656c5033a8d6b00e8eaea07b3624999242e96247" +
		"112dcd019c4191f4643c3ce1605002b2e506e7f1d1ef8d9b8044e46d37c0d526" +
		"3216a87cd783aa185490436c4a0cb2c524e15bc1bfeae703bcbc4b74a0540202" +
		"e8d79cadaae85c6f9c218bc1107d1f5b4b9bd87160e782f4e436eeb17485ab4d"

	wbKeyHex    = "abbb120c09e7114243d1fa0102163b27"
	transKeyHex = "6c9474469ddf7578f3e5ad8a4c703d99"

	primeHex = "b361eb0ab01c3439f2c16ffda7b05e3e320701ebee3e249123c3586765fd5bf6" +
		"c1dfa88bb6bb5da3fde74737cd88b6a26c5ca31d81d18e3515533d08df619317" +
		"063224cf0943a2f29a5fe60c1c31ddf28334ed76a6478a1122fb24c4a94c8711" +
		"617ddfe90cf02e643cd82d4748d6d4a7ca2f47d88563aa2baf6482e124acd7dd"

	gxSize          = 128
	sha1Size        = 20
	aesBlockSize    = 16
	userIDLenOffset = 11
	userIDOffset    = 15
)

var (
	publicKeyBytes  []byte
	wbKeyBytes      []byte
	transKeyBytes   []byte
	bnPrivateKey    *big.Int
	bnPrime         *big.Int
	zeroIV          = make([]byte, aesBlockSize)
	ErrWrongPIN     = errors.New("wrong PIN")
	ErrInvalidHello = errors.New("invalid client hello from TV")
	ErrInvalidAck   = errors.New("invalid client acknowledge from TV")
)

func init() {
	var err error
	publicKeyBytes, err = hex.DecodeString(publicKeyHex)
	if err != nil || len(publicKeyBytes) != gxSize {
		panic("smartcrypto: invalid public key constant")
	}
	wbKeyBytes, err = hex.DecodeString(wbKeyHex)
	if err != nil || len(wbKeyBytes) != aesBlockSize {
		panic("smartcrypto: invalid wbKey constant")
	}
	transKeyBytes, err = hex.DecodeString(transKeyHex)
	if err != nil || len(transKeyBytes) != aesBlockSize {
		panic("smartcrypto: invalid transKey constant")
	}
	var ok bool
	bnPrivateKey, ok = new(big.Int).SetString(privateKeyHex, 16)
	if !ok {
		panic("smartcrypto: invalid privateKey constant")
	}
	bnPrime, ok = new(big.Int).SetString(primeHex, 16)
	if !ok {
		panic("smartcrypto: invalid prime constant")
	}
}

// ServerHello holds the step 1 pairing message and derived intermediate keys.
type ServerHello struct {
	Bytes  []byte
	Hex    string
	Hash   []byte
	AESKey []byte
}

// ClientHello holds the session key material parsed from the TV's step 1 reply.
type ClientHello struct {
	// Ctx is the 16-byte AES-ECB key used to encrypt socket.io remote commands.
	Ctx      []byte
	CtxHex   string
	SKPrime  []byte
	TVUserID string
}

// EncryptParameterDataWithAES applies single-block zero-IV AES-128-CBC (equivalent to ECB)
// with wbKey to each 16-byte block of a 128-byte DH parameter.
func EncryptParameterDataWithAES(in []byte) ([]byte, error) {
	if len(in) != gxSize {
		return nil, fmt.Errorf("smartcrypto: expected %d bytes, got %d", gxSize, len(in))
	}
	block, err := aes.NewCipher(wbKeyBytes)
	if err != nil {
		return nil, err
	}
	out := make([]byte, gxSize)
	for off := 0; off < gxSize; off += aesBlockSize {
		block.Encrypt(out[off:off+aesBlockSize], in[off:off+aesBlockSize])
	}
	return out, nil
}

// DecryptParameterDataWithAES is the inverse of EncryptParameterDataWithAES.
func DecryptParameterDataWithAES(in []byte) ([]byte, error) {
	if len(in) != gxSize {
		return nil, fmt.Errorf("smartcrypto: expected %d bytes, got %d", gxSize, len(in))
	}
	block, err := aes.NewCipher(wbKeyBytes)
	if err != nil {
		return nil, err
	}
	out := make([]byte, gxSize)
	for off := 0; off < gxSize; off += aesBlockSize {
		block.Decrypt(out[off:off+aesBlockSize], in[off:off+aesBlockSize])
	}
	return out, nil
}

// ApplySamyGOKeyTransform runs the 3-round Rijndael transform with transKey.
func ApplySamyGOKeyTransform(in []byte) ([]byte, error) {
	return rijndael3Encrypt(transKeyBytes, in)
}

// GenerateServerHello builds the step 1 GeneratorServerHello payload from userID and the 4-digit TV PIN.
func GenerateServerHello(userID, pin string) (ServerHello, error) {
	pinSum := sha1.Sum([]byte(pin))
	aesKey := append([]byte(nil), pinSum[:16]...)

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return ServerHello{}, err
	}
	encrypted := make([]byte, gxSize)
	cipher.NewCBCEncrypter(block, zeroIV).CryptBlocks(encrypted, publicKeyBytes)

	swapped, err := EncryptParameterDataWithAES(encrypted)
	if err != nil {
		return ServerHello{}, err
	}

	data := make([]byte, 4+len(userID)+gxSize)
	binary.BigEndian.PutUint32(data[0:4], uint32(len(userID)))
	copy(data[4:], userID)
	copy(data[4+len(userID):], swapped)

	dataHash := sha1.Sum(data)

	// Header: 0x01 0x02, 5 zero bytes, uint32BE(len(userID)+132), data, 5 zero bytes.
	hello := make([]byte, 0, 2+5+4+len(data)+5)
	hello = append(hello, 0x01, 0x02, 0, 0, 0, 0, 0)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(userID)+132))
	hello = append(hello, lenBuf[:]...)
	hello = append(hello, data...)
	hello = append(hello, 0, 0, 0, 0, 0)

	return ServerHello{
		Bytes:  hello,
		Hex:    strings.ToUpper(hex.EncodeToString(hello)),
		Hash:   append([]byte(nil), dataHash[:]...),
		AESKey: aesKey,
	}, nil
}

// ParseClientHello verifies the TV's GeneratorClientHello against the PIN-derived key and derives SKPrime and ctx.
func ParseClientHello(clientHelloHex string, dataHash, aesKey []byte, userID string) (ClientHello, error) {
	data, err := hex.DecodeString(strings.TrimSpace(clientHelloHex))
	if err != nil {
		return ClientHello{}, fmt.Errorf("%w: invalid hex: %v", ErrInvalidHello, err)
	}
	if len(data) < userIDOffset+gxSize+sha1Size+5 {
		return ClientHello{}, fmt.Errorf("%w: response too short (%d bytes)", ErrInvalidHello, len(data))
	}

	userIDLen := int(binary.BigEndian.Uint32(data[userIDLenOffset:userIDOffset]))
	needed := userIDOffset + userIDLen + gxSize + sha1Size + 5
	if userIDLen < 0 || len(data) < needed {
		return ClientHello{}, fmt.Errorf("%w: truncated response (need %d, got %d)", ErrInvalidHello, needed, len(data))
	}

	tvUserID := data[userIDOffset : userIDOffset+userIDLen]
	pEncWBGx := data[userIDOffset+userIDLen : userIDOffset+userIDLen+gxSize]

	pEncGx, err := DecryptParameterDataWithAES(pEncWBGx)
	if err != nil {
		return ClientHello{}, err
	}

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return ClientHello{}, err
	}
	pGx := make([]byte, gxSize)
	cipher.NewCBCDecrypter(block, zeroIV).CryptBlocks(pGx, pEncGx)

	bnPGx := new(big.Int).SetBytes(pGx)
	secret := new(big.Int).Exp(bnPGx, bnPrivateKey, bnPrime).Bytes()

	hashStart := userIDOffset + userIDLen + gxSize
	dataHash2 := data[hashStart : hashStart+sha1Size]

	h := sha1.New()
	h.Write(tvUserID)
	h.Write(secret)
	dataHash3 := h.Sum(nil)

	if !bytes.Equal(dataHash2, dataHash3) {
		return ClientHello{}, ErrWrongPIN
	}

	flagPos := hashStart + sha1Size
	if data[flagPos] != 0 {
		return ClientHello{}, fmt.Errorf("%w: unexpected first flag 0x%02x", ErrInvalidHello, data[flagPos])
	}
	if secondFlag := binary.BigEndian.Uint32(data[flagPos+1 : flagPos+5]); secondFlag != 0 {
		return ClientHello{}, fmt.Errorf("%w: unexpected second flag 0x%08x", ErrInvalidHello, secondFlag)
	}

	// SKPrime = SHA1(tvUserID || userID || pGx || publicKey || secret)
	skH := sha1.New()
	skH.Write(tvUserID)
	skH.Write([]byte(userID))
	skH.Write(pGx)
	skH.Write(publicKeyBytes)
	skH.Write(secret)
	skPrime := skH.Sum(nil)

	ctxH := sha1.New()
	ctxH.Write(skPrime)
	ctxH.Write([]byte{0x00})
	skPrimeHash := ctxH.Sum(nil)

	ctx, err := ApplySamyGOKeyTransform(skPrimeHash[:16])
	if err != nil {
		return ClientHello{}, err
	}

	return ClientHello{
		Ctx:      ctx,
		CtxHex:   strings.ToUpper(hex.EncodeToString(ctx)),
		SKPrime:  skPrime,
		TVUserID: string(tvUserID),
	}, nil
}

// GenerateServerAcknowledge builds the step 2 ServerAckMsg hex string from SKPrime.
func GenerateServerAcknowledge(skPrime []byte) string {
	h := sha1.New()
	h.Write(skPrime)
	h.Write([]byte{0x01})
	sum := h.Sum(nil)
	return "0103000000000000000014" + strings.ToUpper(hex.EncodeToString(sum)) + "0000000000"
}

// VerifyClientAcknowledge verifies the TV's step 2 ClientAckMsg against SKPrime.
func VerifyClientAcknowledge(clientAck string, skPrime []byte) bool {
	h := sha1.New()
	h.Write(skPrime)
	h.Write([]byte{0x02})
	sum := h.Sum(nil)
	expected := "0104000000000000000014" + strings.ToUpper(hex.EncodeToString(sum)) + "0000000000"
	return strings.EqualFold(strings.TrimSpace(clientAck), expected)
}

// KeyCommandJSON formats the inner RemoteControl JSON payload in exact SmartCrypto field order.
func KeyCommandJSON(appID, remoteKey string) string {
	return fmt.Sprintf(
		`{"method":"POST","body":{"plugin":"RemoteControl","param1":"uuid:%s","param2":"Click","param3":"%s","param4":false,"api":"SendRemoteKey","version":"1.000"}}`,
		appID, remoteKey,
	)
}

// EncryptAESECB applies PKCS#7 padding and encrypts plaintext with AES-128-ECB.
func EncryptAESECB(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padLen := aesBlockSize - (len(plaintext) % aesBlockSize)
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	for off := 0; off < len(padded); off += aesBlockSize {
		block.Encrypt(out[off:off+aesBlockSize], padded[off:off+aesBlockSize])
	}
	return out, nil
}

// DecryptAESECB decrypts AES-128-ECB ciphertext and strips PKCS#7 padding.
func DecryptAESECB(key, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aesBlockSize != 0 {
		return nil, errors.New("smartcrypto: invalid ciphertext length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ciphertext))
	for off := 0; off < len(ciphertext); off += aesBlockSize {
		block.Decrypt(out[off:off+aesBlockSize], ciphertext[off:off+aesBlockSize])
	}
	padLen := int(out[len(out)-1])
	if padLen == 0 || padLen > aesBlockSize || padLen > len(out) {
		return nil, errors.New("smartcrypto: invalid padding")
	}
	for _, b := range out[len(out)-padLen:] {
		if int(b) != padLen {
			return nil, errors.New("smartcrypto: invalid padding")
		}
	}
	return out[:len(out)-padLen], nil
}

// FormatKeyCommand builds the full socket.io 5::/com.samsung.companion frame for a remote key.
func FormatKeyCommand(ctxKey []byte, sessionID, appID, remoteKey string) (string, error) {
	return FormatCommand(ctxKey, sessionID, KeyCommandJSON(appID, remoteKey))
}

// TextCommandJSON formats a RemoteControl plugin call that types text (api "SendInputString") or
// finishes typing (api "SendInputEnd"). The field layout mirrors SendRemoteKey with the Tizen
// SendInputString arguments (base64 text, "base64") in param2 and param3. No public reference
// documents this call for 2014–2015 TVs, so it is a best-effort guess.
func TextCommandJSON(appID, api, textBase64 string) string {
	dataOfCmd := ""
	if textBase64 != "" {
		dataOfCmd = "base64"
	}
	return fmt.Sprintf(
		`{"method":"POST","body":{"plugin":"RemoteControl","param1":"uuid:%s","param2":"%s","param3":"%s","param4":false,"api":"%s","version":"1.000"}}`,
		appID, textBase64, dataOfCmd, api,
	)
}

// FormatCommand encrypts raw inner JSON and wraps it in the socket.io 5::/com.samsung.companion frame.
func FormatCommand(ctxKey []byte, sessionID, raw string) (string, error) {
	enc, err := EncryptAESECB(ctxKey, []byte(raw))
	if err != nil {
		return "", err
	}

	var ints strings.Builder
	ints.Grow(len(enc) * 4)
	for i, b := range enc {
		if i > 0 {
			ints.WriteByte(',')
		}
		ints.WriteString(strconv.Itoa(int(b)))
	}

	sid := strings.TrimSpace(sessionID)
	if _, err := strconv.Atoi(sid); err != nil {
		encoded, _ := json.Marshal(sid)
		sid = string(encoded)
	}

	return fmt.Sprintf(
		`5::/com.samsung.companion:{"name":"callCommon","args":[{"Session_Id":%s,"body":"[%s]"}]}`,
		sid, ints.String(),
	), nil
}
