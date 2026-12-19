package ports

type Orders interface{ Save(id string) error }
