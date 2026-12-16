package core

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	maxStackDepth = 1024
	maxVMSteps    = 10000
	maxPackBytes  = 1024
)

var (
	ErrStackUnderflow = errors.New("vm stack underflow")
	ErrStackOverflow  = errors.New("vm stack overflow")
	ErrDivisionByZero = errors.New("vm division by zero")
	ErrStepLimit      = errors.New("vm execution step limit exceeded")
)

type Instruction byte

const (
	InstrPushInt  Instruction = 0x0a //10
	InstrAdd      Instruction = 0x0b
	InstrPushByte Instruction = 0x0c
	InstrPack     Instruction = 0x0d
	InstrSub      Instruction = 0x0e
	InstrStore    Instruction = 0x0f
	InstrGet      Instruction = 0xae
	InstrMul      Instruction = 0xea
	InstrDiv      Instruction = 0xfd
)

type Stack struct {
	data []any
	sp   int
}

func NewStack(size int) *Stack {
	return &Stack{
		data: make([]any, 0, size),
		sp:   0,
	}
}

func (s *Stack) Push(v any) {
	s.data = append(s.data, v)
	s.sp++
}

func (s *Stack) pushSafe(v any) error {
	if s.sp >= maxStackDepth {
		return ErrStackOverflow
	}
	s.Push(v)
	return nil
}

func (s *Stack) Pop() any {
	if len(s.data) == 0 {
		return nil
	}
	idx := len(s.data) - 1
	value := s.data[idx]
	s.data = s.data[:idx]
	s.sp--
	return value
}

func (s *Stack) popSafe() (any, error) {
	if len(s.data) == 0 {
		return nil, ErrStackUnderflow
	}
	return s.Pop(), nil
}

func (s *Stack) popInt() (int, error) {
	v, err := s.popSafe()
	if err != nil {
		return 0, err
	}
	n, ok := v.(int)
	if !ok {
		return 0, fmt.Errorf("expected int on stack, got %T", v)
	}
	return n, nil
}

func (s *Stack) popBytes() ([]byte, error) {
	v, err := s.popSafe()
	if err != nil {
		return nil, err
	}
	b, ok := v.([]byte)
	if !ok {
		return nil, fmt.Errorf("expected []byte on stack, got %T", v)
	}
	return b, nil
}

func (s *Stack) popByte() (byte, error) {
	v, err := s.popSafe()
	if err != nil {
		return 0, err
	}
	b, ok := v.(byte)
	if !ok {
		return 0, fmt.Errorf("expected byte on stack, got %T", v)
	}
	return b, nil
}

type VM struct {
	data          []byte
	ip            int // Instruction pointer
	stack         *Stack
	contractState *State
}

func NewVm(data []byte, contractState *State) *VM {
	return &VM{
		data:          data,
		ip:            0,
		stack:         NewStack(128),
		contractState: contractState,
	}
}

func (vm *VM) Run() error {
	if len(vm.data) == 0 {
		return nil
	}
	steps := 0
	for {
		steps++
		if steps > maxVMSteps {
			return ErrStepLimit
		}
		instr := Instruction(vm.data[vm.ip])

		if err := vm.Exec(instr); err != nil {
			return err
		}

		vm.ip++
		if vm.ip > len(vm.data)-1 {
			break
		}
	}
	return nil
}

func (vm *VM) Exec(instr Instruction) error {
	switch instr {
	case InstrGet:
		key, err := vm.stack.popBytes()
		if err != nil {
			return err
		}
		value, err := vm.contractState.Get(key)
		if err != nil {
			return err
		}
		return vm.stack.pushSafe(value)

	case InstrStore:
		key, err := vm.stack.popBytes()
		if err != nil {
			return err
		}
		value, err := vm.stack.popSafe()
		if err != nil {
			return err
		}
		var serializedValue []byte
		switch v := value.(type) {
		case int:
			serializedValue = serializeInt64(int64(v))
		case []byte:
			serializedValue = v
		default:
			return fmt.Errorf("unsupported VM store value type %T", value)
		}
		return vm.contractState.Put(key, serializedValue)

	case InstrPushInt:
		if vm.ip < 1 {
			return fmt.Errorf("invalid InstrPushInt at ip %d", vm.ip)
		}
		return vm.stack.pushSafe(int(vm.data[vm.ip-1]))

	case InstrPushByte:
		if vm.ip < 1 {
			return fmt.Errorf("invalid InstrPushByte at ip %d", vm.ip)
		}
		return vm.stack.pushSafe(byte(vm.data[vm.ip-1]))

	case InstrPack:
		n, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		if n < 0 || n > maxPackBytes {
			return fmt.Errorf("invalid InstrPack size %d", n)
		}
		b := make([]byte, n)
		for i := 0; i < n; i++ {
			bt, err := vm.stack.popByte()
			if err != nil {
				return err
			}
			b[i] = bt
		}
		return vm.stack.pushSafe(b)

	case InstrAdd:
		a, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		b, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		return vm.stack.pushSafe(a + b)

	case InstrSub:
		a, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		b, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		return vm.stack.pushSafe(a - b)

	case InstrMul:
		a, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		b, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		return vm.stack.pushSafe(a * b)

	case InstrDiv:
		b, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		a, err := vm.stack.popInt()
		if err != nil {
			return err
		}
		if b == 0 {
			return ErrDivisionByZero
		}
		return vm.stack.pushSafe(a / b)
	}
	return nil
}

func serializeInt64(value int64) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, uint64(value))
	return buf
}

func deserializeInt64(b []byte) int64 {
	return int64(binary.LittleEndian.Uint64(b))
}
