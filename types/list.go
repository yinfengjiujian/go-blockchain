package types

import (
	"fmt"
	"reflect"
)

// List 是一个通用的泛型动态列表容器，封装了切片的增删查与边界检查操作。
type List[T any] struct {
	Data []T // 底层存储元素的切片
}

// NewList 创建并返回一个空泛型列表实例。
func NewList[T any]() *List[T] {
	return &List[T]{
		Data: []T{},
	}
}

// Get 根据下标返回列表中的元素；若下标越界（大于末尾索引）则触发 panic。
func (l *List[T]) Get(index int) T {
	if index > len(l.Data)-1 {
		err := fmt.Sprintf("the given index (%d) is higher than the length (%d)", index, len(l.Data))
		panic(err)
	}
	return l.Data[index]
}

// Insert 向列表末尾追加一个元素。
func (l *List[T]) Insert(v T) {
	l.Data = append(l.Data, v)
}

// Clear 清空列表中的所有元素。
func (l *List[T]) Clear() {
	l.Data = []T{}
}

// GetIndex 查找元素 v 在列表中的索引（使用 reflect.DeepEqual 深度比较）。
// 若列表中不存在该元素，则返回 -1。
func (l *List[T]) GetIndex(v T) int {
	for i := 0; i < l.Len(); i++ {
		if reflect.DeepEqual(v, l.Data[i]) {
			return i
		}
	}
	return -1
}

// Remove 从列表中移除第一个与 v 相等的元素；若不存在则不做任何操作。
func (l *List[T]) Remove(v T) {
	index := l.GetIndex(v)
	if index == -1 {
		return
	}
	l.Pop(index)
}

// Pop 移除指定下标处的元素，保持其余元素顺序不变。
func (l *List[T]) Pop(index int) {
	l.Data = append(l.Data[:index], l.Data[index+1:]...)
}

// Contains 判断列表中是否包含与 v 深度相等的元素。
func (l *List[T]) Contains(v T) bool {
	for i := 0; i < len(l.Data); i++ {
		if reflect.DeepEqual(l.Data[i], v) {
			return true
		}
	}
	return false
}

// Last 返回列表中的最后一个元素（调用前需确保列表非空）。
func (l List[T]) Last() T {
	return l.Data[l.Len()-1]
}

// Len 返回列表当前包含的元素个数。
func (l *List[T]) Len() int {
	return len(l.Data)
}
