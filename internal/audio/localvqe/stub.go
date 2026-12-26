//go:build (!production && !localvqe) || !windows || !amd64 || !cgo

package localvqe

func Available() bool { return false }

type Processor struct{}

func NewProcessor() *Processor                                         { return nil }
func (*Processor) Process([]int16, bool, uint64, uint64) (bool, error) { return false, nil }
func (*Processor) Close()                                              {}
