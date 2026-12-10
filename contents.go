package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// legacy konten.page → contents.screen
var mapContentScreens = map[string]int{
	"homepage":     0,
	"headersearch": 1,
}

// legacy konten.jenisItem → contents.content_type
var mapContentTypes = map[string]int{
	"produk": 0,
	"banner": 1,
}

// legacy konten.route (what a banner opens) → contents.link
var mapContentLinks = map[string]string{
	"produk":  "products",
	"paket":   "products",
	"resep":   "recipes",
	"promo":   "promotions",
	"voucher": "vouchers",
}

type Content struct {
	OldID       int64
	Page        string
	ContentType string
	Title       string
	Position    int64
	Route       sql.NullString
	Visible     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type ContentItem struct {
	OldContentID int64
	Item         string
	Caption      string
	Choice       sql.NullInt64
}

// importContents copies the legacy konten sections and their konten_item items: products sections keep the
// products found among those imported (each once), banners sections their pictures (from
// PHOTO_DIRECTORY/kontenItem, as webp) and, where it was imported, what each opens (pilihan → link_id). Promotions
// and vouchers are not imported, so their banners open nothing in particular (link_id NULL), like a missing
// target. Sections of an unknown page or type are left out.
func importContents(
	ctx context.Context,
	mysql *sql.DB,
	tx pgx.Tx,
	sellerID uuid.UUID,
	mapProducts map[int64]Product,
	mapPackIDs map[int64]uuid.UUID,
	recipes []Recipe,
	mapRecipeOldIDs map[int64]int,
) error {
	rows, err := mysql.QueryContext(
		ctx,
		`SELECT
			id
			, page
			, jenisItem
			, namaDivisi
			, urutan
			, route
			, isShown = 1
			, createdAt
			, IFNULL(updatedAt, createdAt)
		FROM konten
		ORDER BY id`,
	)
	if err != nil {
		return err
	}
	var contents []Content
	for rows.Next() {
		var content Content
		if err = rows.Scan(
			&content.OldID,
			&content.Page,
			&content.ContentType,
			&content.Title,
			&content.Position,
			&content.Route,
			&content.Visible,
			&content.CreatedAt,
			&content.UpdatedAt,
		); err != nil {
			_ = rows.Close()
			return err
		}
		contents = append(contents, content)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			idKonten
			, item
			, IFNULL(keterangan, '')
			, pilihan
		FROM konten_item
		ORDER BY id`,
	)
	if err != nil {
		return err
	}
	mapItems := map[int64][]ContentItem{}
	for rows.Next() {
		var item ContentItem
		var choice sql.NullString
		if err = rows.Scan(&item.OldContentID, &item.Item, &item.Caption, &choice); err != nil {
			_ = rows.Close()
			return err
		}
		if choice.Valid {
			var n int64
			if _, err := fmt.Sscan(choice.String, &n); err == nil {
				item.Choice = sql.NullInt64{Int64: n, Valid: true}
			}
		}
		mapItems[item.OldContentID] = append(mapItems[item.OldContentID], item)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, content := range contents {
		screen, ok := mapContentScreens[content.Page]
		if !ok {
			log(slog.LevelWarn, "content skipped: unknown page", "id", content.OldID, "page", content.Page)
			continue
		}
		contentType, ok := mapContentTypes[content.ContentType]
		if !ok {
			log(slog.LevelWarn, "content skipped: unknown type", "id", content.OldID, "jenisItem", content.ContentType)
			continue
		}
		var link *string
		if contentType == 1 {
			value, ok := mapContentLinks[content.Route.String]
			if !ok {
				log(slog.LevelWarn, "content skipped: banners without a known route", "id", content.OldID, "route", content.Route.String)
				continue
			}
			link = &value
		}
		var contentID uuid.UUID
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO contents (
				record_status
				, screen
				, content_type
				, title
				, position
				, link
				, visible
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id`,
			recordStatusActive,
			screen,
			contentType,
			content.Title,
			max(content.Position, 0),
			link,
			content.Visible,
			sellerID,
			content.CreatedAt.UnixNano(),
			sellerID,
			content.UpdatedAt.UnixNano(),
		).Scan(&contentID); err != nil {
			return err
		}
		items := mapItems[content.OldID]
		// legacy lists items newest first (id DESC), as content_items are read; insert oldest first so their
		// uuidv7 ids keep that order
		seen := map[uuid.UUID]struct{}{}
		for _, item := range items {
			var productID, linkID *uuid.UUID
			var photo *string
			var photoChecksum string
			var photoBytesize int64
			if contentType == 0 {
				var oldID int64
				if _, err := fmt.Sscan(item.Item, &oldID); err != nil {
					continue
				}
				product, ok := mapProducts[oldID]
				if !ok {
					log(slog.LevelWarn, "content item skipped: product not imported", "content", content.OldID, "product", oldID)
					continue
				}
				if _, ok := seen[product.ID]; ok {
					continue
				}
				seen[product.ID] = struct{}{}
				productID = &product.ID
			} else {
				src := fmt.Sprintf("%s/kontenItem/%s", os.Getenv("PHOTO_DIRECTORY"), item.Item)
				if _, err := os.Stat(src); err != nil {
					log(slog.LevelWarn, "content item skipped: picture not found", "content", content.OldID, "item", item.Item)
					continue
				}
				filename := fmt.Sprintf("%s.webp", uuid.NewV4().String())
				dst := fmt.Sprintf("%s/%s", os.Getenv("PHOTO_DIRECTORY"), filename)
				photos = append(photos, dst)
				switch filepath.Ext(src) {
				case ".jpg", ".jpeg":
					err = jpeg2webp(src, dst)
				case ".png":
					err = png2webp(src, dst)
				case ".webp":
					err = copyFile(src, dst)
				default:
					err = errors.New("content item picture: unsupported " + filepath.Ext(src))
				}
				if err != nil {
					return err
				}
				data, err := os.ReadFile(dst)
				if err != nil {
					return err
				}
				checksum := sha256.Sum256(data)
				photoChecksum = hex.EncodeToString(checksum[:])
				photoBytesize = int64(len(data))
				photo = &filename
				if item.Choice.Valid {
					switch content.Route.String {
					case "produk":
						if product, ok := mapProducts[item.Choice.Int64]; ok {
							linkID = &product.ID
						}
					case "paket":
						if id, ok := mapPackIDs[item.Choice.Int64]; ok {
							linkID = &id
						}
					case "resep":
						if i, ok := mapRecipeOldIDs[item.Choice.Int64]; ok {
							linkID = &recipes[i].ID
						}
					}
				}
			}
			var itemID uuid.UUID
			if err = tx.QueryRow(
				ctx,
				`INSERT INTO content_items (
					record_status
					, content_id
					, product_id
					, photo
					, link_id
					, caption
					, created_by
					, created_at
					, updated_by
					, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				RETURNING id`,
				recordStatusActive,
				contentID,
				productID,
				photo,
				linkID,
				item.Caption,
				sellerID,
				content.CreatedAt.UnixNano(),
				sellerID,
				content.UpdatedAt.UnixNano(),
			).Scan(&itemID); err != nil {
				return err
			}
			if photo == nil {
				continue
			}
			if _, err = tx.Exec(
				ctx,
				`INSERT INTO photos (
					record_status
					, filename
					, mimetype
					, bytesize
					, checksum
					, table_name
					, table_id
					, created_by
					, created_at
					, updated_by
					, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
				recordStatusActive,
				*photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"content_items",
				itemID,
				sellerID,
				content.CreatedAt.UnixNano(),
				sellerID,
				content.UpdatedAt.UnixNano(),
			); err != nil {
				return err
			}
		}
	}
	return nil
}
