//go:build linux || darwin

package kitty

func writeTestSHMFrame(w *SHMWriter, id int, payload []byte) (string, error) {
	obj, err := w.Create(id, len(payload))
	if err != nil {
		return "", err
	}
	copy(obj.Data(), payload)
	if err := obj.Close(); err != nil {
		return "", err
	}
	return obj.Name(), nil
}
