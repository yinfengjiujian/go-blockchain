package api

import (
	"net/http"

	"github.com/go-kit/log"
	"github.com/labstack/echo/v4"
)

type ServerConfig struct {
	Logger     log.Logger
	ListenAddr string
}

type ServiceAPI struct {
	ServerConfig
}

func NewServerAPI(cfg ServerConfig) *ServiceAPI {
	return &ServiceAPI{
		ServerConfig: cfg,
	}
}

func (s *ServiceAPI) StartAPI() error {
	e := echo.New()
	e.GET("/block/:hashorid", s.handleGetBlock)
	return e.Start(s.ListenAddr)
}

func (s *ServiceAPI) handleGetBlock(context echo.Context) error {
	return context.JSON(http.StatusOK, map[string]any{"msg": "Hello duanml this is ETH!"})
}
