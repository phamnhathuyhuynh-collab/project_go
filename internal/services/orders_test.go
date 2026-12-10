package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

type orderRepoStub struct {
	order *models.Order
	err   error
}

func (r orderRepoStub) FindByID(context.Context, int64) (*models.Order, error) { return r.order, r.err }
func (r orderRepoStub) Reserve(context.Context, int64, int64) (*models.Order, error) {
	return r.order, r.err
}
func (r orderRepoStub) Cancel(context.Context, int64, int64) (*models.Order, error) {
	return r.order, r.err
}
func (r orderRepoStub) ListByBuyer(context.Context, int64, int, int) ([]models.Order, int64, error) {
	return nil, 0, r.err
}

func TestOrderGetOwnership(t *testing.T) {
	for _, tc := range []struct {
		name string
		repo orderRepoStub
		want error
	}{
		{"owner", orderRepoStub{order: &models.Order{BuyerID: 1}}, nil},
		{"other buyer", orderRepoStub{order: &models.Order{BuyerID: 2}}, repositories.ErrOrderNotOwner},
		{"missing", orderRepoStub{err: sql.ErrNoRows}, repositories.ErrOrderNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewOrderService(tc.repo).Get(context.Background(), 1, 1)
			if !errors.Is(err, tc.want) {
				t.Fatalf("erreur = %v, attendu %v", err, tc.want)
			}
		})
	}
}

func TestOrderPagination(t *testing.T) {
	s := NewOrderService(orderRepoStub{})
	maxInt := int(^uint(0) >> 1)
	for _, tc := range []struct{ page, limit int }{{0, 20}, {1, 0}, {1, 101}, {maxInt, 2}} {
		if _, err := s.List(context.Background(), 1, tc.page, tc.limit); !errors.Is(err, ErrInvalidOrderPagination) {
			t.Fatalf("pagination invalide acceptée : %+v", tc)
		}
	}
	page, err := s.List(context.Background(), 1, 1, 20)
	if err != nil || page.Items == nil || page.Total != 0 {
		t.Fatalf("page vide invalide : %+v, %v", page, err)
	}
}

func TestOrderPaginationSingleItem(t *testing.T) {
	s := NewOrderService(orderRepoStub{})
	for _, number := range []int{1, int(^uint(0) >> 1)} {
		page, err := s.List(context.Background(), 1, number, 1)
		if err != nil || page.Page != number || page.Limit != 1 || page.Items == nil {
			t.Fatalf("pagination limit=1 : %+v, %v", page, err)
		}
	}
}
