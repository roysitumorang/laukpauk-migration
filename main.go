package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"
	"uuid"

	"github.com/coregx/coregex"
	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/kolesa-team/go-webp/decoder"
	"github.com/kolesa-team/go-webp/encoder"
	"github.com/kolesa-team/go-webp/webp"
	"github.com/nyaruka/phonenumbers"
	"golang.org/x/crypto/argon2"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

var sb strings.Builder
var photos []string

const recordStatusActive = 0

// the backend's DiscountTypeFixedAmount: discount_rate is rupiah off the selling price
const discountTypeFixedAmount = 0
const numbers = "0123456789"
const lowerCasedAlphabets = "123456789abcdefghijkmnopqrstuvwxyz"

type User struct {
	ID    uuid.UUID
	OldID int64
	Name,
	MobilePhone,
	Username,
	Password,
	ReferralCode,
	Photo string
	IsVerified int
	CreatedBy,
	UpdatedBy,
	ReferrerID *uuid.UUID
	OldCreatedBy,
	OldUpdatedBy,
	OldReferrerID *int64
	CreatedAt,
	UpdatedAt time.Time
}
type ProductCategory struct {
	ID    uuid.UUID
	OldID int64
	Name,
	Description,
	Photo string
	CreatedAt,
	UpdatedAt time.Time
}
type Product struct {
	ID                   uuid.UUID
	OldID                int64
	ProductCategoryID    uuid.UUID
	ProductCategoryName  string
	OldProductCategoryID int64
	Name,
	Photo,
	Description string
	ReadyStock,
	Pinned bool
	Hits,
	Price,
	Discount int64
	CreatedAt,
	UpdatedAt time.Time
}
type ProductVariant struct {
	ProductCategoryID   uuid.UUID
	ProductCategoryName string
	ProductID           uuid.UUID
	OldProductID        int64
	ProductName,
	ProductPhoto string
	StockUnit               string
	WeightInGrams           int64
	Price                   int64
	DiscountType            int
	DiscountRate            int64
	DiscountMinimumQuantity int64
	DiscountAmount          int64
	SalePrice               int64
	Description             string
	CreatedAt,
	UpdatedAt time.Time
}
type Banner struct {
	Name,
	Description,
	Photo string
	Visible   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}
type RecipeGuide struct {
	OldRecipeID int64
	Instruction string
}

// RecipeItemVariant is a product's variant a recipe item can be a quantity of.
type RecipeItemVariant struct {
	ID        uuid.UUID
	StockUnit string
}
type RecipeItem struct {
	OldRecipeID  int64
	OldProductID int64
	Dose,
	Note string
}
type Recipe struct {
	ID    uuid.UUID
	OldID int64
	Name,
	Photo,
	Description,
	InstagramLink,
	FacebookLink string
	CreatedAt time.Time
	UpdatedAt time.Time
	Guides    []RecipeGuide
	Items     []RecipeItem
}
type ContentItem struct {
	OldContentID int64
	Item,
	Caption string
	Choice sql.NullInt64
}
type Content struct {
	ID          uuid.UUID
	OldID       int64
	Screen      int
	ContentType int
	Title       string
	Position    int64
	Link        sql.NullString
	Route       string
	Visible     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Items       []ContentItem
}

func main() {
	ctx := context.Background()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		AddSource: true,
	}))
	slog.SetDefault(logger)
	err := godotenv.Load(".env")
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	now := time.Now()
	regex := coregex.MustCompile("[^A-Za-z0-9_.-]")
	var sb strings.Builder
	mysql, err := sql.Open("mysql", os.Getenv("MYSQL_DSN"))
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	if err = mysql.PingContext(ctx); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	config, err := pgxpool.ParseConfig(os.Getenv("PG_DSN"))
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	pg, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	if err = pg.Ping(ctx); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	temporaryPassword := os.Getenv("TEMPORARY_PASSWORD")
	tx, err := pg.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.Serializable,
	})
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func(ctx context.Context) {
		if err = tx.Rollback(ctx); errors.Is(err, pgx.ErrTxClosed) {
			err = nil
		}
		if err != nil {
			log(slog.LevelError, err.Error())
		}
	}(ctx)
	// admins
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/admin/admin-default.png", os.Getenv("PHOTO_DIRECTORY"))
	src := sb.String()
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/admin-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst := sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	rows, err := mysql.QueryContext(
		ctx,
		`SELECT
			id
			, nama
			, telepon
			, username
			, createdBy
			, createdAt
			, updatedBy
			, updatedAt
		FROM admin
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var sellers []User
	mapUsernames := map[string]struct{}{}
	mapMobilePhones := map[string]struct{}{}
	for rows.Next() {
		var seller User
		if err = rows.Scan(
			&seller.OldID,
			&seller.Name,
			&seller.MobilePhone,
			&seller.Username,
			&seller.OldCreatedBy,
			&seller.CreatedAt,
			&seller.OldUpdatedBy,
			&seller.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if seller.Username == "" {
			seller.Username = randomString(6)
		} else {
			seller.Username = strings.ToLower(regex.ReplaceAllString(seller.Username, ""))
		}
		for {
			if _, ok := mapUsernames[seller.Username]; !ok {
				mapUsernames[seller.Username] = struct{}{}
				break
			}
			seller.Username = randomString(6)
		}
		mobilePhone, err := phonenumbers.Parse(seller.MobilePhone, "ID")
		if err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		seller.MobilePhone = phonenumbers.Format(mobilePhone, phonenumbers.E164)
		for {
			if _, ok := mapMobilePhones[seller.MobilePhone]; !ok {
				mapMobilePhones[seller.MobilePhone] = struct{}{}
				break
			}
			sb.Reset()
			_, _ = sb.WriteString(seller.MobilePhone)
			_, _ = sb.WriteString(randomNumber(1))
			seller.MobilePhone = sb.String()
		}
		encryptedPassword, err := hashPassword(&sb, temporaryPassword)
		if err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if encryptedPassword != nil {
			seller.Password = *encryptedPassword
		}
		if seller.OldCreatedBy != nil && *seller.OldCreatedBy == 0 {
			seller.OldCreatedBy = nil
		}
		if seller.OldUpdatedBy != nil && *seller.OldUpdatedBy == 0 {
			seller.OldUpdatedBy = nil
		}
		sellers = append(sellers, seller)
	}
	var userID, sellerID uuid.UUID
	mapUserIDs := map[int64]uuid.UUID{}
	for i, seller := range sellers {
		// the owner, bigben, is the account the backend's migrations seed
		if seller.Username == "bigben" {
			if err = tx.QueryRow(
				ctx,
				`SELECT id
				FROM users
				WHERE username = $1`,
				"bigben",
			).Scan(&seller.ID); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			userID = seller.ID
			sellerID = seller.ID
		} else if err = tx.QueryRow(
			ctx,
			`INSERT INTO users (
				role
				, status
				, name
				, mobile_phone_confirmed_at
				, mobile_phone
				, username
				, encrypted_password
				, photo
				, user_level
				, created_at
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id`,
			"seller",
			"active",
			seller.Name,
			seller.UpdatedAt.UnixNano(),
			seller.MobilePhone,
			seller.Username,
			seller.Password,
			"seller-default.png",
			"staff",
			seller.CreatedAt.UnixNano(),
			seller.UpdatedAt.UnixNano(),
		).Scan(&seller.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		mapUserIDs[seller.OldID] = seller.ID
		sellers[i] = seller
	}
	for i, seller := range sellers {
		if seller.OldCreatedBy != nil {
			createdBy, ok := mapUserIDs[*seller.OldCreatedBy]
			if !ok {
				createdBy = userID
			}
			seller.CreatedBy = &createdBy
		}
		if seller.OldUpdatedBy != nil {
			updatedBy, ok := mapUserIDs[*seller.OldUpdatedBy]
			if !ok {
				updatedBy = userID
			}
			seller.UpdatedBy = &updatedBy
		}
		if _, err = tx.Exec(
			ctx,
			`UPDATE users SET
				created_by = $1
				, updated_by = $2
			WHERE id = $3`,
			seller.CreatedBy,
			seller.UpdatedBy,
			seller.ID,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		sellers[i] = seller
	}
	// buyers
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/user/user-default.png", os.Getenv("PHOTO_DIRECTORY"))
	src = sb.String()
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/buyer-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst = sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/seller-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst = sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			id
			, kodeReferal
			, foto
			, nama
			, nomorHP
			, username
			, referencedBy
			, isVerified
			, createdAt
			, updatedAt
		FROM user
		WHERE nama NOT LIKE '%laukpauk%'
			AND nama NOT LIKE '%toko%'
			AND nomorHP != ''
		GROUP BY nomorHP
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var buyers []User
	mapReferralCodes := map[string]struct{}{}
	caser := cases.Title(language.Und, cases.NoLower)
	for rows.Next() {
		var buyer User
		if err = rows.Scan(
			&buyer.OldID,
			&buyer.ReferralCode,
			&buyer.Photo,
			&buyer.Name,
			&buyer.MobilePhone,
			&buyer.Username,
			&buyer.OldReferrerID,
			&buyer.IsVerified,
			&buyer.CreatedAt,
			&buyer.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if buyer.ReferralCode == "" {
			buyer.ReferralCode = randomString(6)
		}
		buyer.ReferralCode = strings.ToUpper(buyer.ReferralCode)
		for {
			if _, ok := mapReferralCodes[buyer.ReferralCode]; !ok {
				mapReferralCodes[buyer.ReferralCode] = struct{}{}
				break
			}
			buyer.ReferralCode = strings.ToUpper(randomString(6))
		}
		buyer.Name = caser.String(buyer.Name)
		if buyer.Username == "" {
			buyer.Username = buyer.Name
		}
		buyer.Username = strings.ToLower(regex.ReplaceAllString(buyer.Username, ""))
		for {
			if _, ok := mapUsernames[buyer.Username]; !ok {
				mapUsernames[buyer.Username] = struct{}{}
				break
			}
			sb.Reset()
			_, _ = sb.WriteString(buyer.Username)
			_, _ = sb.WriteString(randomNumber(2))
			buyer.Username = sb.String()
		}
		mobilePhone, err := phonenumbers.Parse(buyer.MobilePhone, "ID")
		if err != nil {
			log(slog.LevelError, err.Error(), "mobile_phone", buyer.MobilePhone)
			return
		}
		buyer.MobilePhone = phonenumbers.Format(mobilePhone, phonenumbers.E164)
		for {
			if _, ok := mapMobilePhones[buyer.MobilePhone]; !ok {
				mapMobilePhones[buyer.MobilePhone] = struct{}{}
				break
			}
			sb.Reset()
			_, _ = sb.WriteString(buyer.MobilePhone)
			_, _ = sb.WriteString(randomNumber(1))
			buyer.MobilePhone = sb.String()
		}
		if buyer.OldReferrerID != nil && *buyer.OldReferrerID == 0 {
			buyer.OldReferrerID = nil
		}
		buyers = append(buyers, buyer)
	}
	mapBuyers := map[int64]User{}
	for i, buyer := range buyers {
		var photoChecksum string
		var photoBytesize int64
		// a verified number is confirmed; the others confirm it with a code sent from WhatsApp at their next sign-in
		var confirmedAt *int64
		if buyer.IsVerified == 1 {
			confirmedAt = new(buyer.UpdatedAt.UnixNano())
		}
		if buyer.Photo == "user-default.png" {
			buyer.Photo = "buyer-default.png"
		} else {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/user/%s", os.Getenv("PHOTO_DIRECTORY"), buyer.Photo)
			src = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
			buyer.Photo = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), buyer.Photo)
			dst = sb.String()
			photos = append(photos, dst)
			switch filepath.Ext(src) {
			case ".jpg", ".jpeg":
				if err = jpeg2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".png":
				if err = png2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".webp":
				if err = copyFile(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			}
			content, err := os.ReadFile(dst)
			if err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			checksum := sha256.Sum256(content)
			photoChecksum = hex.EncodeToString(checksum[:])
			// the small copy for lists and tiles, as the backend makes at every upload
			if err = writeThumbnail(dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			photoBytesize = int64(len(content))
		}
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO users (
				role
				, status
				, name
				, mobile_phone_confirmed_at
				, mobile_phone
				, username
				, photo
				, user_level
				, referral_code
				, created_at
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id`,
			"buyer",
			"active",
			buyer.Name,
			confirmedAt,
			buyer.MobilePhone,
			buyer.Username,
			buyer.Photo,
			"buyer",
			buyer.ReferralCode,
			buyer.CreatedAt.UnixNano(),
			buyer.UpdatedAt.UnixNano(),
		).Scan(&buyer.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if buyer.Photo != "buyer-default.png" {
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
				buyer.Photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"users",
				buyer.ID,
				buyer.ID,
				buyer.CreatedAt.UnixNano(),
				buyer.ID,
				buyer.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		buyers[i] = buyer
		mapBuyers[buyer.OldID] = buyer
	}
	for i, buyer := range buyers {
		if buyer.OldReferrerID != nil {
			if referrer, ok := mapBuyers[*buyer.OldReferrerID]; ok {
				buyer.ReferrerID = &referrer.ID
			}
		}
		if buyer.ReferrerID != nil {
			if _, err = tx.Exec(
				ctx,
				`UPDATE users SET
					referrer_id = $1
				WHERE id = $2`,
				buyer.ReferrerID,
				buyer.ID,
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		buyers[i] = buyer
	}
	// product_categories
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			id
			, nama
			, keterangan
			, gambar
			, createdAt
			, updatedAt
		FROM kategori_produk
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var productCategories []ProductCategory
	for rows.Next() {
		var productCategory ProductCategory
		if err = rows.Scan(
			&productCategory.OldID,
			&productCategory.Name,
			&productCategory.Description,
			&productCategory.Photo,
			&productCategory.CreatedAt,
			&productCategory.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if productCategory.Photo == "kategori-produk-default.png" {
			productCategory.Photo = "product-category-default.png"
		} else {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/kategoriProduk/%s", os.Getenv("PHOTO_DIRECTORY"), productCategory.Photo)
			if _, err = os.Stat(sb.String()); err != nil && errors.Is(err, os.ErrNotExist) {
				productCategory.Photo = "product-category-default.png"
			}
		}
		productCategories = append(productCategories, productCategory)
	}
	productCategories = append(productCategories, ProductCategory{
		Name:      "Lain-Lain",
		Photo:     "product-category-default.png",
		CreatedAt: now,
		UpdatedAt: now,
	})
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/kategoriProduk/kategori-produk-default.png", os.Getenv("PHOTO_DIRECTORY"))
	src = sb.String()
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/product-category-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst = sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	var defaultProductCategory ProductCategory
	var bundledProductCategory ProductCategory
	mapProductCategories := map[int64]ProductCategory{}
	for i, productCategory := range productCategories {
		var photoChecksum string
		var photoBytesize int64
		if productCategory.Photo != "product-category-default.png" {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/kategoriProduk/%s", os.Getenv("PHOTO_DIRECTORY"), productCategory.Photo)
			src = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
			productCategory.Photo = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), productCategory.Photo)
			dst = sb.String()
			photos = append(photos, dst)
			switch filepath.Ext(src) {
			case ".jpg", ".jpeg":
				if err = jpeg2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".png":
				if err = png2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".webp":
				if err = copyFile(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			}
			content, err := os.ReadFile(dst)
			if err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			checksum := sha256.Sum256(content)
			photoChecksum = hex.EncodeToString(checksum[:])
			// the small copy for lists and tiles, as the backend makes at every upload
			if err = writeThumbnail(dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			photoBytesize = int64(len(content))
		}
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO product_categories (
				record_status
				, name
				, description
				, photo
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id`,
			recordStatusActive,
			productCategory.Name,
			productCategory.Description,
			productCategory.Photo,
			sellerID,
			productCategory.CreatedAt.UnixNano(),
			sellerID,
			productCategory.UpdatedAt.UnixNano(),
		).Scan(&productCategory.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if productCategory.Photo != "product-category-default.png" {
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
				productCategory.Photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"product_categories",
				productCategory.ID,
				sellerID,
				productCategory.CreatedAt.UnixNano(),
				sellerID,
				productCategory.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		productCategories[i] = productCategory
		defaultProductCategory = productCategory
		mapProductCategories[productCategory.OldID] = productCategory
		if productCategory.Name == "Paket" {
			bundledProductCategory = productCategory
		}
	}
	// standalone products
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			a.id
			, a.foto
			, a.nama
			, a.idKategoriProduk
			, a.stokAvailable = 1
			, a.superior = 1
			, a.createdAt
			, a.updatedAt
		FROM produk a
		WHERE EXISTS(
			SELECT 1
			FROM penjual b
			WHERE b.id = a.idPenjual
			AND b.namaToko = 'Laukpauk Inpres'
		)
		ORDER BY a.id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var products []Product
	mapProductNames := map[string]struct{}{}
	for rows.Next() {
		var product Product
		if err = rows.Scan(
			&product.OldID,
			&product.Photo,
			&product.Name,
			&product.OldProductCategoryID,
			&product.ReadyStock,
			&product.Pinned,
			&product.CreatedAt,
			&product.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		productName := strings.ToLower(product.Name)
		if _, ok := mapProductNames[productName]; ok {
			continue
		}
		productCategory, ok := mapProductCategories[product.OldProductCategoryID]
		if !ok {
			productCategory = defaultProductCategory
		}
		product.ProductCategoryID = productCategory.ID
		product.ProductCategoryName = productCategory.Name
		if product.Photo == "produk-default.png" {
			product.Photo = "product-default.png"
		} else {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/produk/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			if _, err = os.Stat(sb.String()); err != nil && errors.Is(err, os.ErrNotExist) {
				product.Photo = "product-default.png"
			}
		}
		products = append(products, product)
		mapProductNames[productName] = struct{}{}
	}
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/produk/produk-default.png", os.Getenv("PHOTO_DIRECTORY"))
	src = sb.String()
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/product-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst = sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	mapProducts := map[int64]Product{}
	var params []any
	for i, product := range products {
		var photoChecksum string
		var photoBytesize int64
		if product.Photo != "product-default.png" {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/produk/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			src = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
			product.Photo = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			dst = sb.String()
			photos = append(photos, dst)
			switch filepath.Ext(src) {
			case ".jpg", ".jpeg":
				if err = jpeg2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".png":
				if err = png2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".webp":
				if err = copyFile(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			}
			content, err := os.ReadFile(dst)
			if err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			checksum := sha256.Sum256(content)
			photoChecksum = hex.EncodeToString(checksum[:])
			// the small copy for lists and tiles, as the backend makes at every upload
			if err = writeThumbnail(dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			photoBytesize = int64(len(content))
		}
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO products (
				record_status
				, product_category_id
				, product_category_name
				, name
				, photo
				, description
				, ready_stock
				, pinned
				, hits
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING id`,
			recordStatusActive,
			product.ProductCategoryID,
			product.ProductCategoryName,
			product.Name,
			product.Photo,
			product.Description,
			false,
			product.Pinned,
			product.Hits,
			sellerID,
			product.CreatedAt.UnixNano(),
			sellerID,
			product.UpdatedAt.UnixNano(),
		).Scan(&product.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if product.Photo != "product-default.png" {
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
				product.Photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"products",
				product.ID,
				sellerID,
				product.CreatedAt.UnixNano(),
				sellerID,
				product.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		products[i] = product
		mapProducts[product.OldID] = product
		params = append(params, product.OldID)
	}
	sb.Reset()
	_, _ = sb.WriteString(
		`SELECT
			a.idProduk
			, a.nama
			, a.harga
			, a.diskon
			, a.keterangan
			, b.createdAt
			, b.updatedAt
		FROM produk_harga a
		JOIN produk b ON a.idProduk = b.id
		-- a variant without a price can't have a cost price, which every active variant needs
		WHERE a.harga > 0 AND a.idProduk IN (`,
	)
	for i := range params {
		if i > 0 {
			_, _ = sb.WriteString(",")
		}
		_, _ = sb.WriteString("?")
	}
	_, _ = sb.WriteString(") ORDER BY a.id")
	// product_variants
	rows, err = mysql.QueryContext(
		ctx,
		sb.String(),
		params...,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var productVariants []ProductVariant
	// each product's variants, in order, for the recipe items
	mapProductVariants := map[uuid.UUID][]RecipeItemVariant{}
	mapProductVariantStockUnits := map[uuid.UUID]map[string]struct{}{}
	mapProductLowestSellingPrices := map[uuid.UUID]int64{}
	for rows.Next() {
		var productVariant ProductVariant
		if err = rows.Scan(
			&productVariant.OldProductID,
			&productVariant.StockUnit,
			&productVariant.Price,
			&productVariant.DiscountRate,
			&productVariant.Description,
			&productVariant.CreatedAt,
			&productVariant.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		switch productVariant.StockUnit {
		case "Kg", "1Kg/Tanpa Jeroan", "kg", "1 Kg", "900-1000gr", "1 Kg Bersih", "1Kg/Pakai Jeroan", "1 kg", "1Kg":
			productVariant.WeightInGrams = 1000
		case "200 Gr":
			productVariant.WeightInGrams = 200
		case "200-300gr":
			productVariant.WeightInGrams = 300
		case "50 Gr":
			productVariant.WeightInGrams = 50
		case "1 Ons", "Ons":
			productVariant.WeightInGrams = 100
		case "15 Kg":
			productVariant.WeightInGrams = 15000
		case "5 Kg":
			productVariant.WeightInGrams = 5000
		case "1/4 kg", "1/4 Kg":
			productVariant.WeightInGrams = 250
		case "400-500gr", "500gr", "450-500gr", "1/2 Kg", "1/2kg", "500 Gr", "500GR", "1/2Kg":
			productVariant.WeightInGrams = 500
		case "30 Kg":
			productVariant.WeightInGrams = 30000
		case "400 Gr":
			productVariant.WeightInGrams = 400
		case "10 Kg":
			productVariant.WeightInGrams = 10000
		}
		// diskon is rupiah off the price, as the backend's fixed-amount discount: its amount and the sale price are
		// worked out the same way (no discount when it is negative or not below the price)
		productVariant.DiscountType = discountTypeFixedAmount
		if productVariant.DiscountRate < 0 || productVariant.DiscountRate >= productVariant.Price {
			productVariant.DiscountRate = 0
		}
		productVariant.DiscountAmount = productVariant.DiscountRate
		productVariant.SalePrice = productVariant.Price - productVariant.DiscountAmount
		product, ok := mapProducts[productVariant.OldProductID]
		if !ok {
			continue
		}
		if _, ok := mapProductVariantStockUnits[product.ID][productVariant.StockUnit]; ok {
			continue
		}
		productVariant.ProductCategoryID = product.ProductCategoryID
		productVariant.ProductCategoryName = product.ProductCategoryName
		productVariant.ProductID = product.ID
		productVariant.ProductName = product.Name
		productVariant.ProductPhoto = product.Photo
		productVariants = append(productVariants, productVariant)
		if _, ok := mapProductVariantStockUnits[product.ID]; !ok {
			mapProductVariantStockUnits[product.ID] = map[string]struct{}{}
		}
		mapProductVariantStockUnits[product.ID][productVariant.StockUnit] = struct{}{}
		lowestSellingPrice := mapProductLowestSellingPrices[product.ID]
		if lowestSellingPrice > 0 && productVariant.Price > 0 {
			lowestSellingPrice = min(lowestSellingPrice, productVariant.Price)
		} else if productVariant.Price > 0 {
			lowestSellingPrice = productVariant.Price
		}
		mapProductLowestSellingPrices[product.ID] = lowestSellingPrice
	}
	for _, productVariant := range productVariants {
		lowestSellingPrice := mapProductLowestSellingPrices[productVariant.ProductID]
		var productVariantID uuid.UUID
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO product_variants (
				record_status
				, product_category_id
				, product_category_name
				, product_id
				, product_name
				, product_photo
				, product_ready_stock
				, stock_unit
				, weight_in_grams
				, cost_price
				, selling_price
				, discount_type
				, discount_rate
				, discount_minimum_quantity
				, discount_amount
				, sale_price
				, description
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
			RETURNING id`,
			recordStatusActive,
			productVariant.ProductCategoryID,
			productVariant.ProductCategoryName,
			productVariant.ProductID,
			productVariant.ProductName,
			productVariant.ProductPhoto,
			lowestSellingPrice > 0,
			productVariant.StockUnit,
			productVariant.WeightInGrams,
			// the legacy app had no cost price: it starts as the selling price, for the seller to set (Harga modal)
			productVariant.Price,
			productVariant.Price,
			productVariant.DiscountType,
			productVariant.DiscountRate,
			productVariant.DiscountMinimumQuantity,
			productVariant.DiscountAmount,
			productVariant.SalePrice,
			productVariant.Description,
			sellerID,
			productVariant.CreatedAt.UnixNano(),
			sellerID,
			productVariant.UpdatedAt.UnixNano(),
		).Scan(&productVariantID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		mapProductVariants[productVariant.ProductID] = append(
			mapProductVariants[productVariant.ProductID],
			RecipeItemVariant{ID: productVariantID, StockUnit: productVariant.StockUnit},
		)
	}
	for productID, lowestSellingPrice := range mapProductLowestSellingPrices {
		if _, err = tx.Exec(
			ctx,
			`UPDATE products SET
				ready_stock = $1
				, lowest_selling_price = $2
			WHERE id = $3`,
			lowestSellingPrice > 0,
			lowestSellingPrice,
			productID,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
	}
	// bundled products
	mapPackIDs := map[int64]uuid.UUID{}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			id
			, foto
			, nama
			, harga
			, diskon
			, stockAvailable = 1
			, superior = 1
			, keterangan
			, createdAt
			, updatedAt
		FROM produk_paket
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	products = []Product{}
	for rows.Next() {
		var product Product
		if err = rows.Scan(
			&product.OldID,
			&product.Photo,
			&product.Name,
			&product.Price,
			&product.Discount,
			&product.ReadyStock,
			&product.Pinned,
			&product.Description,
			&product.CreatedAt,
			&product.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		productName := strings.ToLower(product.Name)
		if _, ok := mapProductNames[productName]; ok {
			continue
		}
		// a pack's price is its variant's cost price, which every active variant needs: a pack without one is left out
		if product.Price < 1 {
			continue
		}
		product.ProductCategoryID = bundledProductCategory.ID
		product.ProductCategoryName = bundledProductCategory.Name
		if product.Photo == "paket-default.png" {
			product.Photo = "product-default.png"
		} else {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/paket/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			if _, err = os.Stat(sb.String()); err != nil && errors.Is(err, os.ErrNotExist) {
				product.Photo = "product-default.png"
			}
		}
		products = append(products, product)
		mapProductNames[productName] = struct{}{}
	}
	for i, product := range products {
		var photoChecksum string
		var photoBytesize int64
		if product.Photo != "product-default.png" {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/paket/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			src = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
			product.Photo = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), product.Photo)
			dst = sb.String()
			photos = append(photos, dst)
			switch filepath.Ext(src) {
			case ".jpg", ".jpeg":
				if err = jpeg2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".png":
				if err = png2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".webp":
				if err = copyFile(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			}
			content, err := os.ReadFile(dst)
			if err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			checksum := sha256.Sum256(content)
			photoChecksum = hex.EncodeToString(checksum[:])
			// the small copy for lists and tiles, as the backend makes at every upload
			if err = writeThumbnail(dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			photoBytesize = int64(len(content))
		}
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO products (
				record_status
				, product_category_id
				, product_category_name
				, name
				, photo
				, description
				, ready_stock
				, pinned
				, hits
				, lowest_selling_price
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING id`,
			recordStatusActive,
			product.ProductCategoryID,
			product.ProductCategoryName,
			product.Name,
			product.Photo,
			product.Description,
			product.ReadyStock,
			product.Pinned,
			product.Hits,
			product.Price,
			sellerID,
			product.CreatedAt.UnixNano(),
			sellerID,
			product.UpdatedAt.UnixNano(),
		).Scan(&product.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		mapPackIDs[product.OldID] = product.ID
		if product.Photo != "product-default.png" {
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
				product.Photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"products",
				product.ID,
				sellerID,
				product.CreatedAt.UnixNano(),
				sellerID,
				product.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		// a pack's diskon is rupiah off its price, as for the products' variants
		packDiscount := product.Discount
		if packDiscount < 0 || packDiscount >= product.Price {
			packDiscount = 0
		}
		var packVariantID uuid.UUID
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO product_variants (
				record_status
				, product_category_id
				, product_category_name
				, product_id
				, product_name
				, product_photo
				, product_ready_stock
				, stock_unit
				, weight_in_grams
				, cost_price
				, selling_price
				, discount_type
				, discount_rate
				, discount_minimum_quantity
				, discount_amount
				, sale_price
				, description
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
			RETURNING id`,
			recordStatusActive,
			product.ProductCategoryID,
			product.ProductCategoryName,
			product.ID,
			product.Name,
			product.Photo,
			product.ReadyStock,
			"paket",
			0,
			product.Price,
			product.Price,
			discountTypeFixedAmount,
			packDiscount,
			0,
			packDiscount,
			product.Price-packDiscount,
			"",
			sellerID,
			product.CreatedAt.UnixNano(),
			sellerID,
			product.UpdatedAt.UnixNano(),
		).Scan(&packVariantID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		mapProductVariants[product.ID] = append(mapProductVariants[product.ID], RecipeItemVariant{ID: packVariantID, StockUnit: "paket"})
		products[i] = product
	}
	// banners
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			nama
			, keterangan
			, gambar
			, shown = 1
			, createdAt
			, updatedAt
		FROM banner
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var banners []Banner
	for rows.Next() {
		var banner Banner
		if err = rows.Scan(
			&banner.Name,
			&banner.Description,
			&banner.Photo,
			&banner.Visible,
			&banner.CreatedAt,
			&banner.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		banners = append(banners, banner)
	}
	for _, banner := range banners {
		var photoChecksum string
		var photoBytesize int64
		sb.Reset()
		_, _ = fmt.Fprintf(&sb, "%s/banner/%s", os.Getenv("PHOTO_DIRECTORY"), banner.Photo)
		src = sb.String()
		sb.Reset()
		_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
		banner.Photo = sb.String()
		sb.Reset()
		_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), banner.Photo)
		dst = sb.String()
		photos = append(photos, dst)
		switch filepath.Ext(src) {
		case ".jpg", ".jpeg":
			if err = jpeg2webp(src, dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		case ".png":
			if err = png2webp(src, dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		case ".webp":
			if err = copyFile(src, dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		content, err := os.ReadFile(dst)
		if err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		checksum := sha256.Sum256(content)
		photoChecksum = hex.EncodeToString(checksum[:])
		// the small copy for lists and tiles, as the backend makes at every upload
		if err = writeThumbnail(dst); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		photoBytesize = int64(len(content))
		var bannerID uuid.UUID
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO banners (
				record_status
				, name
				, description
				, photo
				, visible
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id`,
			recordStatusActive,
			banner.Name,
			banner.Description,
			banner.Photo,
			banner.Visible,
			sellerID,
			banner.CreatedAt.UnixNano(),
			sellerID,
			banner.UpdatedAt.UnixNano(),
		).Scan(&bannerID); err != nil {
			log(slog.LevelError, err.Error())
			return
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
			banner.Photo,
			"image/webp",
			photoBytesize,
			photoChecksum,
			"banners",
			bannerID,
			sellerID,
			banner.CreatedAt.UnixNano(),
			sellerID,
			banner.UpdatedAt.UnixNano(),
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
	}
	// recipes
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/resep/resep-default.png", os.Getenv("PHOTO_DIRECTORY"))
	src = sb.String()
	sb.Reset()
	_, _ = fmt.Fprintf(&sb, "%s/recipe-default.png", os.Getenv("PHOTO_DIRECTORY"))
	dst = sb.String()
	photos = append(photos, dst)
	if err = copyFile(src, dst); err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			id
			, foto
			, nama
			, keterangan
			, igLink
			, fbLink
			, createdAt
			, updatedAt
		FROM resep
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var recipes []Recipe
	mapRecipeOldIDs := map[int64]int{}
	for rows.Next() {
		var recipe Recipe
		if err = rows.Scan(
			&recipe.OldID,
			&recipe.Photo,
			&recipe.Name,
			&recipe.Description,
			&recipe.InstagramLink,
			&recipe.FacebookLink,
			&recipe.CreatedAt,
			&recipe.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		recipes = append(recipes, recipe)
		mapRecipeOldIDs[recipe.OldID] = len(recipes) - 1
	}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			idResep
			, langkah
		FROM resep_cara_buat
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var recipeGuide RecipeGuide
		if err = rows.Scan(
			&recipeGuide.OldRecipeID,
			&recipeGuide.Instruction,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if i, ok := mapRecipeOldIDs[recipeGuide.OldRecipeID]; ok {
			recipes[i].Guides = append(recipes[i].Guides, recipeGuide)
		}
	}
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			idResep
			, idProduk
			, takaran
			, catatan
		FROM resep_item
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var recipeItem RecipeItem
		if err = rows.Scan(
			&recipeItem.OldRecipeID,
			&recipeItem.OldProductID,
			&recipeItem.Dose,
			&recipeItem.Note,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if i, ok := mapRecipeOldIDs[recipeItem.OldRecipeID]; ok {
			recipes[i].Items = append(recipes[i].Items, recipeItem)
		}
	}
	for i, recipe := range recipes {
		var photoChecksum string
		var photoBytesize int64
		if recipe.Photo == "resep-default.png" {
			recipe.Photo = "recipe-default.png"
		} else {
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/resep/%s", os.Getenv("PHOTO_DIRECTORY"), recipe.Photo)
			src = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
			recipe.Photo = sb.String()
			sb.Reset()
			_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), recipe.Photo)
			dst = sb.String()
			photos = append(photos, dst)
			switch filepath.Ext(src) {
			case ".jpg", ".jpeg":
				if err = jpeg2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".png":
				if err = png2webp(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			case ".webp":
				if err = copyFile(src, dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
			}
			content, err := os.ReadFile(dst)
			if err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			checksum := sha256.Sum256(content)
			photoChecksum = hex.EncodeToString(checksum[:])
			// the small copy for lists and tiles, as the backend makes at every upload
			if err = writeThumbnail(dst); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
			photoBytesize = int64(len(content))
		}
		if err = tx.QueryRow(
			ctx,
			`INSERT INTO recipes (
				record_status
				, name
				, photo
				, description
				, instagram_link
				, facebook_link
				, created_by
				, created_at
				, updated_by
				, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING id`,
			recordStatusActive,
			recipe.Name,
			recipe.Photo,
			recipe.Description,
			recipe.InstagramLink,
			recipe.FacebookLink,
			sellerID,
			recipe.CreatedAt.UnixNano(),
			sellerID,
			recipe.UpdatedAt.UnixNano(),
		).Scan(&recipe.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if recipe.Photo != "recipe-default.png" {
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
				recipe.Photo,
				"image/webp",
				photoBytesize,
				photoChecksum,
				"recipes",
				recipe.ID,
				sellerID,
				recipe.CreatedAt.UnixNano(),
				sellerID,
				recipe.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		for _, recipeGuide := range recipe.Guides {
			if _, err = tx.Exec(
				ctx,
				`INSERT INTO recipe_guides (
					record_status
					, recipe_id
					, instruction
					, created_by
					, created_at
					, updated_by
					, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				recordStatusActive,
				recipe.ID,
				recipeGuide.Instruction,
				sellerID,
				recipe.CreatedAt.UnixNano(),
				sellerID,
				recipe.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		for _, recipeItem := range recipe.Items {
			product, ok := mapProducts[recipeItem.OldProductID]
			if !ok {
				continue
			}
			variants := mapProductVariants[product.ID]
			if len(variants) == 0 {
				continue
			}
			// a recipe item is now a quantity of one of the product's variants. The legacy takaran is free text
			// ("2 ikat", "1/2 kg", "secukupnya"): a leading whole number is the quantity and the rest names the variant's
			// stock unit; when no stock unit matches, the item is 1 of the product's first variant and the takaran is
			// kept in the note
			dose := strings.TrimSpace(recipeItem.Dose)
			quantity := int64(1)
			unit := dose
			if fields := strings.Fields(dose); len(fields) > 1 {
				if n, err := strconv.ParseInt(fields[0], 10, 64); err == nil && n > 0 {
					quantity = n
					unit = strings.Join(fields[1:], " ")
				}
			}
			variant := variants[0]
			matched := false
			for _, v := range variants {
				if strings.EqualFold(strings.ReplaceAll(v.StockUnit, " ", ""), strings.ReplaceAll(unit, " ", "")) {
					variant = v
					matched = true
					break
				}
			}
			note := strings.TrimSpace(recipeItem.Note)
			if !matched {
				quantity = 1
				if dose != "" {
					sb.Reset()
					_, _ = fmt.Fprintf(&sb, "Takaran: %s", dose)
					if note != "" {
						_, _ = fmt.Fprintf(&sb, ". %s", note)
					}
					note = sb.String()
				}
			}
			if _, err = tx.Exec(
				ctx,
				`INSERT INTO recipe_items (
					record_status
					, recipe_id
					, product_id
					, product_name
					, product_photo
					, product_ready_stock
					, product_variant_id
					, product_variant_stock_unit
					, quantity
					, note
					, created_by
					, created_at
					, updated_by
					, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
				recordStatusActive,
				recipe.ID,
				product.ID,
				product.Name,
				product.Photo,
				product.ReadyStock,
				variant.ID,
				variant.StockUnit,
				quantity,
				note,
				sellerID,
				recipe.CreatedAt.UnixNano(),
				sellerID,
				recipe.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		recipes[i] = recipe
	}
	// contents: home (screen 0) and search (screen 1) sections of products (content_type 0) or banners (1)
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			id
			, CASE page WHEN 'homepage' THEN 0 ELSE 1 END
			, CASE jenisItem WHEN 'produk' THEN 0 ELSE 1 END
			, namaDivisi
			, GREATEST(urutan, 0)
			, CASE
				WHEN jenisItem = 'produk' THEN NULL
				WHEN route IN ('produk', 'paket') THEN 'products'
				WHEN route = 'resep' THEN 'recipes'
				WHEN route = 'promo' THEN 'promotions'
				ELSE 'vouchers'
			END
			, IFNULL(route, '')
			, isShown = 1
			, createdAt
			, IFNULL(updatedAt, createdAt)
		FROM konten
		WHERE page IN ('homepage', 'headersearch')
			AND (
				jenisItem = 'produk'
				OR (jenisItem = 'banner' AND route IN ('produk', 'paket', 'resep', 'promo', 'voucher'))
			)
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	var contents []Content
	mapContentOldIDs := map[int64]int{}
	for rows.Next() {
		var content Content
		if err = rows.Scan(
			&content.OldID,
			&content.Screen,
			&content.ContentType,
			&content.Title,
			&content.Position,
			&content.Link,
			&content.Route,
			&content.Visible,
			&content.CreatedAt,
			&content.UpdatedAt,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		contents = append(contents, content)
		mapContentOldIDs[content.OldID] = len(contents) - 1
	}
	// content_items: newest first in legacy (id DESC), so inserted oldest first for their uuidv7 ids to keep that order
	rows, err = mysql.QueryContext(
		ctx,
		`SELECT
			idKonten
			, item
			, IFNULL(keterangan, '')
			, CAST(pilihan AS SIGNED)
		FROM konten_item
		ORDER BY id`,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		log(slog.LevelError, err.Error())
		return
	}
	defer func() {
		_ = rows.Close()
	}()
	for rows.Next() {
		var contentItem ContentItem
		if err = rows.Scan(
			&contentItem.OldContentID,
			&contentItem.Item,
			&contentItem.Caption,
			&contentItem.Choice,
		); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		if i, ok := mapContentOldIDs[contentItem.OldContentID]; ok {
			contents[i].Items = append(contents[i].Items, contentItem)
		}
	}
	for i, content := range contents {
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
			content.Screen,
			content.ContentType,
			content.Title,
			content.Position,
			content.Link,
			content.Visible,
			sellerID,
			content.CreatedAt.UnixNano(),
			sellerID,
			content.UpdatedAt.UnixNano(),
		).Scan(&content.ID); err != nil {
			log(slog.LevelError, err.Error())
			return
		}
		mapContentProducts := map[uuid.UUID]struct{}{}
		for _, contentItem := range content.Items {
			var productID, linkID *uuid.UUID
			var photo *string
			var photoChecksum string
			var photoBytesize int64
			if content.ContentType == 0 {
				var oldProductID int64
				if oldProductID, err = strconv.ParseInt(contentItem.Item, 10, 64); err != nil {
					err = nil
					continue
				}
				product, ok := mapProducts[oldProductID]
				if !ok {
					continue
				}
				// a product once per section
				if _, ok = mapContentProducts[product.ID]; ok {
					continue
				}
				mapContentProducts[product.ID] = struct{}{}
				productID = &product.ID
			} else {
				sb.Reset()
				_, _ = fmt.Fprintf(&sb, "%s/kontenItem/%s", os.Getenv("PHOTO_DIRECTORY"), contentItem.Item)
				src = sb.String()
				if _, err = os.Stat(src); err != nil && errors.Is(err, os.ErrNotExist) {
					err = nil
					continue
				}
				sb.Reset()
				_, _ = fmt.Fprintf(&sb, "%s.webp", uuid.NewV4().String())
				filename := sb.String()
				photo = &filename
				sb.Reset()
				_, _ = fmt.Fprintf(&sb, "%s/%s", os.Getenv("PHOTO_DIRECTORY"), filename)
				dst = sb.String()
				photos = append(photos, dst)
				switch filepath.Ext(src) {
				case ".jpg", ".jpeg":
					if err = jpeg2webp(src, dst); err != nil {
						log(slog.LevelError, err.Error())
						return
					}
				case ".png":
					if err = png2webp(src, dst); err != nil {
						log(slog.LevelError, err.Error())
						return
					}
				case ".webp":
					if err = copyFile(src, dst); err != nil {
						log(slog.LevelError, err.Error())
						return
					}
				}
				data, err := os.ReadFile(dst)
				if err != nil {
					log(slog.LevelError, err.Error())
					return
				}
				checksum := sha256.Sum256(data)
				photoChecksum = hex.EncodeToString(checksum[:])
				// the small copy for lists and tiles, as the backend makes at every upload
				if err = writeThumbnail(dst); err != nil {
					log(slog.LevelError, err.Error())
					return
				}
				photoBytesize = int64(len(data))
				// what the banner opens; promotions and vouchers are not imported, so theirs open nothing
				if contentItem.Choice.Valid {
					switch content.Route {
					case "produk":
						if product, ok := mapProducts[contentItem.Choice.Int64]; ok {
							linkID = &product.ID
						}
					case "paket":
						if packID, ok := mapPackIDs[contentItem.Choice.Int64]; ok {
							linkID = &packID
						}
					case "resep":
						if j, ok := mapRecipeOldIDs[contentItem.Choice.Int64]; ok {
							linkID = &recipes[j].ID
						}
					}
				}
			}
			var contentItemID uuid.UUID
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
				content.ID,
				productID,
				photo,
				linkID,
				contentItem.Caption,
				sellerID,
				content.CreatedAt.UnixNano(),
				sellerID,
				content.UpdatedAt.UnixNano(),
			).Scan(&contentItemID); err != nil {
				log(slog.LevelError, err.Error())
				return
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
				contentItemID,
				sellerID,
				content.CreatedAt.UnixNano(),
				sellerID,
				content.UpdatedAt.UnixNano(),
			); err != nil {
				log(slog.LevelError, err.Error())
				return
			}
		}
		contents[i] = content
	}
	if err = tx.Commit(ctx); err != nil {
		log(slog.LevelError, err.Error())
	}
}

func log(level slog.Level, msg string, args ...any) {
	switch level {
	case slog.LevelDebug:
		slog.Debug(msg, args...)
	case slog.LevelInfo:
		slog.Info(msg, args...)
	case slog.LevelWarn:
		slog.Warn(msg, args...)
	case slog.LevelError:
		var name string
		pc, file, line, _ := runtime.Caller(1)
		if fn := runtime.FuncForPC(pc); fn != nil {
			name = fn.Name()
		}
		sb.Reset()
		_, _ = fmt.Fprintf(&sb, "%s:%d", file, line)
		args = append(
			args,
			"func", name,
			"file", sb.String(),
			"line", line,
		)
		slog.Error(msg, args...)
		for i := range photos {
			_ = os.RemoveAll(photos[i])
		}
	}
}

func string2ByteSlice(str string) []byte {
	return unsafe.Slice(unsafe.StringData(str), len(str))
}

func byteSlice2String(bs []byte) string {
	return *(*string)(unsafe.Pointer(&bs))
}

func randomString(length int) string {
	randomBytes := make([]byte, length)
	for {
		if _, err := rand.Read(randomBytes); err == nil {
			break
		}
	}
	for i := range length {
		randomBytes[i] = lowerCasedAlphabets[randomBytes[i]%34]
	}
	return byteSlice2String(randomBytes)
}

func randomNumber(length int) string {
	randomBytes := make([]byte, length)
	for {
		if _, err := rand.Read(randomBytes); err == nil {
			break
		}
	}
	for i := range length {
		randomBytes[i] = numbers[randomBytes[i]%10]
	}
	return byteSlice2String(randomBytes)
}

func copyFile(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		_ = source.Close()
	}()
	destination, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		_ = destination.Close()
	}()
	if _, err = io.Copy(destination, source); err != nil {
		return err
	}
	if err = destination.Sync(); err != nil {
		return err
	}
	return os.Chmod(dst, 0644)
}

func jpeg2webp(src, dst string) error {
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		_ = input.Close()
	}()
	image, err := jpeg.Decode(input)
	if err != nil {
		return err
	}
	output, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		_ = output.Close()
	}()
	options, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 80)
	if err != nil {
		return err
	}
	if err = webp.Encode(output, image, options); err != nil {
		return err
	}
	return os.Chmod(dst, 0644)
}

// thumbnailWidth and thumbnailPath match the backend (helper.PhotoThumbnailWidth, helper.PhotoThumbnailFilename): a
// photo's small copy is <uuid>_thumb.webp, 400 px wide.
const thumbnailWidth = 400

func thumbnailPath(photo string) string {
	return strings.TrimSuffix(photo, ".webp") + "_thumb.webp"
}

// writeThumbnail writes the small copy of a stored webp photo next to it (removed with the photos on failure).
func writeThumbnail(photo string) error {
	input, err := os.Open(photo)
	if err != nil {
		return err
	}
	defer func() {
		_ = input.Close()
	}()
	img, err := webp.Decode(input, &decoder.Options{})
	if err != nil {
		return err
	}
	dst := thumbnailPath(photo)
	photos = append(photos, dst)
	output, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		_ = output.Close()
	}()
	options, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 75)
	if err != nil {
		return err
	}
	if err = webp.Encode(output, thumbnail(img, thumbnailWidth), options); err != nil {
		return err
	}
	return os.Chmod(dst, 0644)
}

// thumbnail scales img down to width pixels wide, keeping its proportions; each new pixel is the average of the
// pixels it covers (the backend's helper.Thumbnail). An image no wider than width is returned as it is.
func thumbnail(img image.Image, width int) image.Image {
	bounds := img.Bounds()
	sourceWidth, sourceHeight := bounds.Dx(), bounds.Dy()
	if sourceWidth <= width {
		return img
	}
	height := max(1, sourceHeight*width/sourceWidth)
	response := image.NewRGBA64(image.Rect(0, 0, width, height))
	for y := range height {
		y0, y1 := bounds.Min.Y+y*sourceHeight/height, bounds.Min.Y+(y+1)*sourceHeight/height
		for x := range width {
			x0, x1 := bounds.Min.X+x*sourceWidth/width, bounds.Min.X+(x+1)*sourceWidth/width
			var r, g, b, a, n uint64
			for sy := y0; sy < max(y1, y0+1); sy++ {
				for sx := x0; sx < max(x1, x0+1); sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					r, g, b, a, n = r+uint64(cr), g+uint64(cg), b+uint64(cb), a+uint64(ca), n+1
				}
			}
			response.SetRGBA64(x, y, color.RGBA64{R: uint16(r / n), G: uint16(g / n), B: uint16(b / n), A: uint16(a / n)})
		}
	}
	return response
}

func png2webp(src, dst string) error {
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		_ = input.Close()
	}()
	image, err := png.Decode(input)
	if err != nil {
		return err
	}
	output, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		_ = output.Close()
	}()
	options, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 80)
	if err != nil {
		return err
	}
	if err = webp.Encode(output, image, options); err != nil {
		return err
	}
	return os.Chmod(dst, 0644)
}

var defaultArgon2Params = &argon2Params{
	SaltLength: 16,
	KeyLength:  32,
	Iterations: 1,
	Memory:     64 * 1024,
	Threads:    uint8(runtime.NumCPU()),
}

type argon2Params struct {
	// length of salt in bytes
	SaltLength uint32

	// length of derived key
	KeyLength uint32

	// number of iterations
	Iterations uint32

	// memory cost in KiB
	Memory uint32

	// number of parallel threads
	Threads uint8
}

func hashPassword(sb *strings.Builder, password string, params ...*argon2Params) (*string, error) {
	sb.Reset()
	param := defaultArgon2Params
	if len(params) > 0 {
		param = params[0]
	}
	salt := make([]byte, param.SaltLength)
	_, err := rand.Read(salt)
	if err != nil {
		return nil, err
	}
	key := argon2.IDKey(
		string2ByteSlice(password),
		salt,
		param.Iterations,
		param.Memory,
		param.Threads,
		param.KeyLength,
	)
	b64Enc := base64.RawStdEncoding
	_, _ = fmt.Fprintf(
		sb,
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		param.Memory,
		param.Iterations,
		param.Threads,
		b64Enc.EncodeToString(salt),
		b64Enc.EncodeToString(key),
	)
	return new(sb.String()), nil
}
