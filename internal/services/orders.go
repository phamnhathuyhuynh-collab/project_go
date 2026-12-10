package services

import (
	"context"
	"database/sql"
	"errors"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

var ErrInvalidOrderPagination = errors.New("pagination des commandes invalide")

type OrderPage struct {
	Items []models.Order `json:"items"`
	Page  int            `json:"page"`
	Limit int            `json:"limit"`
	Total int64          `json:"total"`
}

type OrderService struct {
	orders repositories.OrderRepository
	// Un verrou par drop, partagé entre réservation et annulation.
	// PostgreSQL reste la protection entre plusieurs instances du serveur.
	stockLocks dropLocks
}

func NewOrderService(orders repositories.OrderRepository) *OrderService {
	return &OrderService{orders: orders}
}

func (s *OrderService) Reserve(ctx context.Context, dropID, buyerID int64) (*models.Order, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unlock := s.stockLocks.lock(dropID)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.orders.Reserve(ctx, dropID, buyerID)
}

func (s *OrderService) Get(ctx context.Context, orderID, userID int64) (*models.Order, error) {
	order, err := s.orders.FindByID(ctx, orderID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, repositories.ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if order.BuyerID != userID {
		return nil, repositories.ErrOrderNotOwner
	}
	return order, nil
}

func (s *OrderService) List(ctx context.Context, userID int64, page, limit int) (OrderPage, error) {
	maxInt := int(^uint(0) >> 1)
	if page < 1 || limit < 1 || limit > 100 || (page-1) > maxInt/limit {
		return OrderPage{}, ErrInvalidOrderPagination
	}
	items, total, err := s.orders.ListByBuyer(ctx, userID, page, limit)
	if err != nil {
		return OrderPage{}, err
	}
	if items == nil {
		items = []models.Order{}
	}
	return OrderPage{Items: items, Page: page, Limit: limit, Total: total}, nil
}

func (s *OrderService) Cancel(ctx context.Context, orderID, buyerID int64) (*models.Order, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Le drop_id d'une commande est immuable. Get vérifie aussi le propriétaire.
	order, err := s.Get(ctx, orderID, buyerID)
	if err != nil {
		return nil, err
	}
	unlock := s.stockLocks.lock(order.DropID)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Le repository revérifie le propriétaire et le statut dans sa transaction.
	return s.orders.Cancel(ctx, orderID, buyerID)
}
