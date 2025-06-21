package core

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStack(t *testing.T) {
	s := NewStack(128)
	s.Push(1)
	s.Push(2)

	value := s.Pop()
	assert.Equal(t, value, 2)

	fmt.Println(s.data)
}

func TestVM(t *testing.T) {
	data := []byte{0x02, 0x0a, 0x03, 0x0a, 0x0b, 0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0x0f}
	pushFOO := []byte{0x4f, 0x0c, 0x4f, 0x0c, 0x46, 0x0c, 0x03, 0x0a, 0x0d, 0xae}
	data = append(data, pushFOO...)

	constractState := NewState()
	vm := NewVm(data, constractState)
	assert.Nil(t, vm.Run())

	// fmt.Printf("%+v\n", vm.stack.data)
	value := vm.stack.Pop().([]byte)
	valueSerialized := deserializeInt64(value)
	assert.Equal(t, valueSerialized, int64(5))

	// valuesByte, err := constractState.Get([]byte("FOO"))
	// assert.Nil(t, err)
	// assert.Equal(t, value, int64(5))

}

func TestVMMul(t *testing.T) {
	data := []byte{0x02, 0xa, 0x02, 0xa, 0xea}
	constractState := NewState()
	vm := NewVm(data, constractState)
	assert.Nil(t, vm.Run())

	value := vm.stack.Pop().(int)
	assert.Equal(t, value, 4)
}

func TestVMDiv(t *testing.T) {
	data := []byte{0x04, 0xa, 0x02, 0xa, 0xfd}
	constractState := NewState()
	vm := NewVm(data, constractState)
	assert.Nil(t, vm.Run())

	value := vm.stack.Pop().(int)
	assert.Equal(t, value, 2)
}
