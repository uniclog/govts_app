//go:build !localvqe || !windows || !amd64 || !cgo

package localvqe

const Compiled = false

func Available() bool { return false }

type Reference struct{}

func (*Reference) Push([]byte) {}
func (*Reference) Reset()      {}

type Processor struct{}

func NewProcessor(*Reference) *Processor                                     { return nil }
func (*Processor) Process([]int16, bool, bool, uint64, uint64) (bool, error) { return false, nil }
func (*Processor) Close()                                                    {}
