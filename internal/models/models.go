package models

import "time"

type UserRole string

const (
	RoleBuyer  UserRole = "buyer"
	RoleSeller UserRole = "seller"
)

// User contient le hash du mot de passe uniquement pour les échanges internes.
type User struct {
	ID           int64     `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         UserRole  `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
}

type OrderStatus string

const (
	OrderReserved       OrderStatus = "reserved"
	OrderPaymentPending OrderStatus = "payment_pending"
	OrderPaid           OrderStatus = "paid"
	OrderPaymentFailed  OrderStatus = "payment_failed"
	OrderExpired        OrderStatus = "expired"
	OrderCancelled      OrderStatus = "cancelled"
)

type Drop struct {
	ID             int64      `json:"id"`
	SellerID       int64      `json:"seller_id"`
	Product        string     `json:"product"`
	Description    string     `json:"description"`
	PriceCents     int64      `json:"price_cents"`
	InitialStock   int64      `json:"initial_stock"`
	AvailableStock int64      `json:"available_stock"`
	OpensAt        time.Time  `json:"opens_at"`
	ClosesAt       *time.Time `json:"closes_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Status         DropStatus `json:"status"`
}

type DropStatus string

const (
	DropUpcoming DropStatus = "upcoming"
	DropLive     DropStatus = "live"
	DropSoldOut  DropStatus = "sold_out"
	DropClosed   DropStatus = "closed"
)

func (d Drop) StatusAt(now time.Time) DropStatus {
	if now.Before(d.OpensAt) {
		return DropUpcoming
	}
	if d.ClosesAt != nil && !now.Before(*d.ClosesAt) {
		return DropClosed
	}
	if d.AvailableStock == 0 {
		return DropSoldOut
	}
	return DropLive
}

type DropStats struct {
	InitialStock   int64 `json:"initial_stock"`
	Reserved       int64 `json:"reserved"`
	PaymentPending int64 `json:"payment_pending"`
	Paid           int64 `json:"paid"`
	Remaining      int64 `json:"remaining"`
	RevenueCents   int64 `json:"revenue_cents"`
}

type DropUpdate struct {
	Product      *string
	Description  *string
	PriceCents   *int64
	InitialStock *int64
	OpensAt      *time.Time
	ClosesAtSet  bool
	ClosesAt     *time.Time
}

type Order struct {
	ID         int64       `json:"id"`
	DropID     int64       `json:"drop_id"`
	BuyerID    int64       `json:"buyer_id"`
	Status     OrderStatus `json:"status"`
	ReservedAt time.Time   `json:"reserved_at"`
	PaidAt     *time.Time  `json:"paid_at,omitempty"`
}
