package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

const accountImportBase = "/api/users/import/"

func (s *Server) accountImportRoutes() {
	s.Handle("GET", accountImportBase+"template", "user.manage", false, false, func(q *Request) (any, error) {
		content, err := configxlsx.Write("accounts", false, nil)
		if err != nil {
			return nil, err
		}
		return contracts.ConfigWorkbook{Filename: "账号导入.xlsx", ContentBase64: base64.StdEncoding.EncodeToString(content)}, nil
	})
	s.Handle("POST", accountImportBase+"preview", "user.manage", false, false, s.previewAccountImport)
	s.Handle("POST", accountImportBase+"apply", "user.manage", false, false, s.applyAccountImport)
}

func accountImportFileID(actor int64, data []byte) string {
	return fmt.Sprintf("account-import/%d/%x", actor, sha256.Sum256(data))
}

func (s *Server) previewAccountImport(q *Request) (any, error) {
	data, _, err := readTransferFile(q)
	if err != nil {
		return nil, err
	}
	rows, err := readAccountImport(data)
	if err != nil {
		return nil, err
	}
	db := s.DB.Reader(q.Context())
	valid, err := validateAccountImport(q.Context(), db, rows)
	if err != nil {
		return nil, err
	}
	policy, err := s.accountPasswordPolicy(q.Context(), db)
	if err != nil {
		return nil, err
	}
	status := policy.status()
	canApply := valid && status.InitialPasswordUsable
	var token string
	if canApply {
		token, err = s.Box.Encrypt(accountImportFileID(q.User.ID(), data))
		if err != nil {
			return nil, err
		}
	}
	return contracts.AccountImportPreview{Rows: rows, DefaultPassword: status, CanApply: canApply, Token: token}, nil
}

const accountImportTTL = 24 * time.Hour

func (s *Server) applyAccountImport(q *Request) (any, error) {
	data, token, err := readTransferFile(q)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(token, "enc:v2:") {
		return nil, conflict("请先预检工作簿")
	}
	fileID, err := s.Box.Decrypt(token)
	if err != nil || fileID != accountImportFileID(q.User.ID(), data) {
		return nil, conflict("预检已失效，请重新预检此文件")
	}
	ctx, actor, receipt := q.Context(), q.User.ID(), security.HashToken(token)
	if previous, err := loadAccountImport(ctx, s.DB.Reader(ctx), actor, receipt); !errors.Is(err, sql.ErrNoRows) {
		return previous, err
	}
	// A finished import is replayed from its receipt; a new apply must follow its preflight within a day.
	if _, err := s.Box.DecryptWithin(token, accountImportTTL); err != nil {
		return nil, conflict("预检已超过 24 小时，请重新预检此文件")
	}
	rows, err := readAccountImport(data)
	if err != nil {
		return nil, err
	}
	// Matching order prevents overlapping batches from acquiring username locks in reverse order.
	order := make([]int, len(rows))
	for i := range rows {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return strings.ToLower(rows[order[i]].Username) < strings.ToLower(rows[order[j]].Username)
	})
	// Pre-compute PBKDF2 password hashes outside the DB transaction so large imports do not hold settings/user locks.
	var precomputedPassword string
	var precomputedHashes []string
	if prePolicy, pErr := s.accountPasswordPolicy(ctx, s.DB.Reader(ctx)); pErr == nil {
		if pw, pwErr := prePolicy.defaultPassword(); pwErr == nil {
			hashes := make([]string, len(rows))
			for i := range rows {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				hashes[i] = security.HashPassword(pw)
			}
			precomputedPassword, precomputedHashes = pw, hashes
		}
	}
	var result contracts.AccountImportResult
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		id, err := store.Insert(ctx, tx, "user_imports", store.Row{"requested_by": actor, "receipt": receipt, "accounts": "[]"})
		if err != nil {
			return err
		}
		valid, err := validateAccountImport(ctx, tx, rows)
		if err != nil {
			return err
		}
		if !valid {
			return conflict("账号数据已变化，请重新预检")
		}
		policy, err := s.lockAccountPasswordPolicy(ctx, tx)
		if err != nil {
			return err
		}
		password, err := policy.defaultPassword()
		if err != nil {
			return err
		}
		hashes := precomputedHashes
		if len(hashes) != len(rows) || password != precomputedPassword {
			hashes = make([]string, len(rows))
			for i := range rows {
				if err := ctx.Err(); err != nil {
					return err
				}
				hashes[i] = security.HashPassword(password)
			}
		}
		accounts := make([]contracts.ImportedAccount, len(rows))
		for _, i := range order {
			row := rows[i]
			accountID, err := store.Insert(ctx, tx, "users", newAccount(row.Username, row.DisplayName, row.Email, row.Enabled, hashes[i]))
			if err != nil {
				return err
			}
			accounts[i] = contracts.ImportedAccount{ID: accountID, Username: row.Username, DisplayName: row.DisplayName, Enabled: row.Enabled}
		}
		if err := store.Update(ctx, tx, "user_imports", id, store.Row{"accounts": store.JSON(accounts)}); err != nil {
			return err
		}
		detail := auditContext(store.Row{
			"object_name":    fmt.Sprintf("导入 %d 个账号", len(accounts)),
			"scope_type":     "global",
			"changed_fields": []string{"username", "display_name", "email", "enabled"},
		})
		if _, err = tx.ExecContext(ctx, "INSERT INTO audit_logs(created_at,username,action,target,detail,ip) VALUES(CURRENT_TIMESTAMP,$1,'account_import.apply',$2,$3,$4)",
			q.User.User["username"], store.String(id), store.JSON(detail), q.ClientIP()); err != nil {
			return err
		}
		result = contracts.AccountImportResult{ImportID: id, Created: len(accounts), Accounts: accounts}
		return nil
	})
	var dbError interface{ SQLState() string }
	if errors.As(err, &dbError) && dbError.SQLState() == "23505" {
		// A retry may have raced the first commit. Otherwise an account name was taken.
		previous, readErr := loadAccountImport(ctx, s.DB.Reader(ctx), actor, receipt)
		if !errors.Is(readErr, sql.ErrNoRows) {
			return previous, readErr
		}
		return nil, conflict("有用户名已被占用，请重新预检")
	}
	return result, err
}

func loadAccountImport(ctx context.Context, db store.Queryer, actor int64, receipt string) (contracts.AccountImportResult, error) {
	saved, err := store.One(ctx, db, "SELECT id,accounts FROM user_imports WHERE requested_by=$1 AND receipt=$2", actor, receipt)
	if err != nil {
		return contracts.AccountImportResult{}, err
	}
	var accounts []contracts.ImportedAccount
	if err = json.Unmarshal([]byte(store.String(saved["accounts"])), &accounts); err != nil {
		return contracts.AccountImportResult{}, err
	}
	return contracts.AccountImportResult{ImportID: store.Int(saved["id"]), Created: len(accounts), Accounts: accounts}, nil
}

func readAccountImport(data []byte) ([]contracts.AccountImportRow, error) {
	book, err := configxlsx.Read(data, "accounts", false)
	if err != nil {
		return nil, invalid(err.Error())
	}
	rows := make([]contracts.AccountImportRow, 0, len(book.Rows))
	for _, source := range book.Rows {
		row := contracts.AccountImportRow{
			Row:         source.Number,
			Username:    strings.TrimSpace(source.Cells["用户名"]),
			DisplayName: strings.TrimSpace(source.Cells["显示名称"]),
			Email:       strings.TrimSpace(source.Cells["邮箱"]),
			Errors:      []string{},
		}
		if !accountName.MatchString(row.Username) {
			row.Errors = append(row.Errors, "用户名需为 2–32 位，可包含字母、数字、下划线、点、@ 和连字符，首位为字母或数字")
		}
		for _, message := range []string{displayNameError(row.DisplayName), emailError(row.Email)} {
			if message != "" {
				row.Errors = append(row.Errors, message)
			}
		}
		switch strings.ToLower(strings.TrimSpace(source.Cells["启用"])) {
		case "", "是", "true", "1":
			row.Enabled = true
		case "否", "false", "0":
		default:
			row.Errors = append(row.Errors, "启用列请填写「是」或「否」")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func validateAccountImport(ctx context.Context, db store.Queryer, rows []contracts.AccountImportRow) (bool, error) {
	counts, existing := map[string]int{}, map[string]bool{}
	var names []any
	var parameters []string
	for _, row := range rows {
		if !accountName.MatchString(row.Username) {
			continue
		}
		name := strings.ToLower(row.Username)
		if counts[name] == 0 {
			names = append(names, name)
			parameters = append(parameters, fmt.Sprintf("$%d", len(names)))
		}
		counts[name]++
	}
	if len(names) > 0 {
		query := "SELECT lower(username) AS username FROM users WHERE deleted_at IS NULL AND lower(username) IN (" + strings.Join(parameters, ",") + ")"
		found, err := store.Query(ctx, db, query, names...)
		if err != nil {
			return false, err
		}
		for _, user := range found {
			existing[store.String(user["username"])] = true
		}
	}
	valid := true
	for i := range rows {
		row := &rows[i]
		name := strings.ToLower(row.Username)
		if counts[name] > 1 {
			row.Errors = append(row.Errors, "工作簿内用户名重复")
		}
		if existing[name] {
			row.Errors = append(row.Errors, "用户名已存在")
		}
		valid = valid && len(row.Errors) == 0
	}
	return valid, nil
}
