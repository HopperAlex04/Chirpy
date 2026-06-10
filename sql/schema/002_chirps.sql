-- +goose Up
CREATE TABLE chirps (
    id UUID primary key,
    created_at TIME not null,
    updated_at TIME not null,
    body TEXT not null,
    user_id UUID,
    constraint fk_user_id
    FOREIGN KEY (user_id) references users(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE chirps;
