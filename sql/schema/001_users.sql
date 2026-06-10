-- +goose Up
CREATE TABLE users (
    id UUID primary key,
    created_at TIME not null,
    updated_at TIME not null,
    email TEXT
);

-- +goose Down
DROP TABLE users;
