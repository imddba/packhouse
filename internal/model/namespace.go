package model

import "time"

type NamespaceStatus string

const (
	NamespacePending  NamespaceStatus = "pending"
	NamespaceApproved NamespaceStatus = "approved"
)

type Namespace struct {
	ID          int64
	Format      Format
	Prefix      string
	OwnerGroup  string
	Status      NamespaceStatus
	RequestedBy string
	ReviewedBy  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type NamespaceFilter struct {
	Status NamespaceStatus
	Format Format
}
