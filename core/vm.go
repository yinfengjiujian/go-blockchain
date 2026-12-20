package core

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	maxStackDepth = 1024  // 虚拟机操作数栈最大深度限制，防止栈溢出
	maxVMSteps    = 10000 // 单次执行允许的最大指令步数，防止死循环耗尽资源
	maxPackBytes  = 1024  // InstrPack 单次打包字节数组的最大长度限制
)

var (
	// ErrStackUnderflow 表示操作数栈为空或元素不足时尝试弹出元素。
	ErrStackUnderflow = errors.New("vm stack underflow")
	// ErrStackOverflow 表示压栈时超出最大栈深度限制。
	ErrStackOverflow = errors.New("vm stack overflow")
	// ErrDivisionByZero 表示执行 InstrDiv 时除数为 0。
	ErrDivisionByZero = errors.New("vm division by zero")
	// ErrStepLimit 表示指令执行总步数超过 maxVMSteps 上限。
	ErrStepLimit = errors.New("vm execution step limit exceeded")
)

// Instruction 表示自定义栈式虚拟机支持的字节码指令操作码。
type Instruction byte

const (
	InstrPushInt  Instruction = 0x0a // 将前一个字节作为 int 压入栈中
	InstrAdd      Instruction = 0x0b // 弹出栈顶两个整数相加后将结果压栈
	InstrPushByte Instruction = 0x0c // 将前一个字节作为 byte 压入栈中
	InstrPack     Instruction = 0x0d // 弹出长度 n 及随后 n 个 byte 打包为 []byte 压栈
	InstrSub      Instruction = 0x0e // 弹出栈顶两个整数相减 (a - b) 后将结果压栈
	InstrStore    Instruction = 0x0f // 弹出键与值并写入合约状态库 State
	InstrGet      Instruction = 0xae // 弹出键并从合约状态库 State 读取对应值压栈
	InstrMul      Instruction = 0xea // 弹出栈顶两个整数相乘后将结果压栈
	InstrDiv      Instruction = 0xfd // 弹出栈顶两个整数做整除 (a / b) 后将结果压栈
)

// Stack 表示虚拟机运行时使用的 LIFO（后进先出）操作数栈。
type Stack struct {
	data []any // 栈内存储的值切片（可存放 int、byte 或 []byte）
	sp   int   // 当前栈指针（栈内元素个数）
}

// NewStack 创建并返回一个初始容量为 size 的空操作数栈。
func NewStack(size int) *Stack {
	return &Stack{
		data: make([]any, 0, size),
		sp:   0,
	}
}

// Push 将一个元素压入栈顶并递增栈指针。
func (s *Stack) Push(v any) {
	s.data = append(s.data, v)
	s.sp++
}

// pushSafe 在检查不超过 maxStackDepth 后安全压栈，超限时返回 ErrStackOverflow。
func (s *Stack) pushSafe(v any) error {
	if s.sp >= maxStackDepth {
		return ErrStackOverflow
	}
	s.Push(v)
	return nil
}

// Pop 弹出并返回栈顶元素；若栈为空则返回 nil。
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

// popSafe 安全弹出栈顶元素；若栈为空则返回 ErrStackUnderflow。
func (s *Stack) popSafe() (any, error) {
	if len(s.data) == 0 {
		return nil, ErrStackUnderflow
	}
	return s.Pop(), nil
}

// popInt 安全弹出栈顶元素并断言其为 int 类型。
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

// popBytes 安全弹出栈顶元素并断言其为 []byte 类型。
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

// popByte 安全弹出栈顶元素并断言其为 byte 类型。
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

// VM 是轻量级栈式智能合约虚拟机，负责解释执行合约字节码并读写合约键值状态 State。
type VM struct {
	data          []byte // 待执行的合约字节码指令序列
	ip            int    // 指令指针（Instruction Pointer），指向当前执行字节位置
	stack         *Stack // 运行时操作数栈
	contractState *State // 关联的持久化/可回滚合约键值状态存储
}

// NewVm 根据字节码 data 和合约状态存储 contractState 创建一个新的 VM 实例。
func NewVm(data []byte, contractState *State) *VM {
	return &VM{
		data:          data,
		ip:            0,
		stack:         NewStack(128),
		contractState: contractState,
	}
}

// Run 从 ip=0 开始顺序解释执行字节码直到结束，期间受 maxVMSteps 步数上限约束。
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

// Exec 分发并执行单条虚拟机指令，操作运行时栈与合约状态。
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

// serializeInt64 将 int64 整数按 8 字节小端序编码为切片，供 VM 持久化存储使用。
func serializeInt64(value int64) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, uint64(value))
	return buf
}

// deserializeInt64 将 8 字节小端序切片解码还原为 int64 整数。
func deserializeInt64(b []byte) int64 {
	return int64(binary.LittleEndian.Uint64(b))
}
