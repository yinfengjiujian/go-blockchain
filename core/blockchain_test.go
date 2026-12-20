package core

import (
	"testing"

	"github.com/go-kit/log"
	"github.com/stretchr/testify/assert"
	"github.com/yinfengjiujian/blockChain/types"
)

func TestNewBlockChain(t *testing.T) {
	bc := NewBlockChainWithGenesis(t)
	assert.NotNil(t, bc.validator)
	// 区块高度为0
	assert.Equal(t, bc.Height(), uint32(0))
}

func NewBlockChainWithGenesis(t *testing.T) *BlockChain {

	bc, err := NewBlockChain(log.NewNopLogger(), randomBlock(t, 0, types.Hash{}))
	assert.Nil(t, err)
	return bc
}

func TestAddBlock(t *testing.T) {
	bc := NewBlockChainWithGenesis(t)

	lenBlocks := 1000
	for i := 0; i < lenBlocks; i++ {
		block := randomBlock(t, uint32(i+1), getPrevBlockHash(t, bc, uint32(i+1)))
		assert.Nil(t, bc.AddBlock(block))
	}

	// 区块高度为 lenBlocks，且创世头与最新头均可正常查询
	assert.Equal(t, bc.Height(), uint32(lenBlocks))
	assert.True(t, bc.HasBlock(uint32(lenBlocks)))
	_, err := bc.GetHeader(0)
	assert.Nil(t, err)
	_, err = bc.GetHeader(uint32(lenBlocks))
	assert.Nil(t, err)

	// 不能随便添加区块高度为89的 区块  所以 判断为notNil  就是有异常抛出的，所以为notNil  达到预期
	assert.NotNil(t, bc.AddBlock(randomBlock(t, 89, types.Hash{})))
}

func TestHasBlock(t *testing.T) {
	bc := NewBlockChainWithGenesis(t)
	assert.True(t, bc.HasBlock(0))

	assert.False(t, bc.HasBlock(1))
	assert.False(t, bc.HasBlock(100))
}

func TestAddBlockToHigh(t *testing.T) {
	// 创建一个区块，加入了 创世纪区块
	bc := NewBlockChainWithGenesis(t)

	assert.Nil(t, bc.AddBlock(randomBlock(t, 1, getPrevBlockHash(t, bc, uint32(1)))))

	// 然后就能添加区块高度为  3 的了？
	err := bc.AddBlock(randomBlock(t, 3, types.Hash{}))
	// 区块不连续，居然可以成功？
	assert.NotNil(t, err)
}

// 测试获取区块的Header  是否对
func TestGetHeader(t *testing.T) {
	bc := NewBlockChainWithGenesis(t)
	lenBlocks := 1000
	for i := 0; i < lenBlocks; i++ {
		// 创建一个 高度为 uint32(i+1) 的区块
		block := randomBlock(t, uint32(i+1), getPrevBlockHash(t, bc, uint32(i+1)))
		// 加入到区块链上
		assert.Nil(t, bc.AddBlock(block))
		// fmt.Printf("当前区块的高度: %v \n", block.Height)
		// 获取刚加入的区块block的对应 Header
		header, err := bc.GetHeader(block.Height)
		assert.Nil(t, err)
		// 比较获取到的header 是否同一个
		assert.Equal(t, header, block.Header)
	}

}

func TestGetBlock(t *testing.T) {
	bc := NewBlockChainWithGenesis(t)
	lenBlocks := 100

	for i := 0; i < lenBlocks; i++ {
		block := randomBlock(t, uint32(i+1), getPrevBlockHash(t, bc, uint32(i+1)))
		assert.Nil(t, bc.AddBlock(block))

		fetchedBlock, err := bc.GetBlock(block.Height)
		assert.Nil(t, err)
		assert.Equal(t, fetchedBlock, block)
	}
}

func getPrevBlockHash(t *testing.T, bc *BlockChain, height uint32) types.Hash {
	prevHeader, err := bc.GetHeader(height - 1)
	assert.Nil(t, err)
	return BlockHasher{}.Hash(prevHeader)
}
