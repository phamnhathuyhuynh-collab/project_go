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
	ID             int64     `json:"id"`
	SellerID       int64     `json:"seller_id"`
	Product        string    `json:"product"`
	Description    string    `json:"description"`
	PriceCents     int64     `json:"price_cents"`
	InitialStock   int64     `json:"initial_stock"`
	AvailableStock int64     `json:"available_stock"`
	OpensAt        time.Time `json:"opens_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Order struct {
	ID         int64       `json:"id"`
	DropID     int64       `json:"drop_id"`
	BuyerID    int64       `json:"buyer_id"`
	Status     OrderStatus `json:"status"`
	ReservedAt time.Time   `json:"reserved_at"`
	PaidAt     *time.Time  `json:"paid_at,omitempty"`
}
