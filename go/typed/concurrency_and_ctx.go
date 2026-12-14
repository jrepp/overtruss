package typed

import (
	"go/ast"
	"go/token"
	"go/types"
)

const (
	checkReentrantMutex       = "reentrant-mutex"
	checkAliveInCleanupWrites = "alive-in-cleanup-writes"
)

type heldCall struct {
	pos    token.Pos
	callee *types.Func
	held   []*types.Var
}

type funcLockSummary struct {
	locks     map[*types.Var]bool
	edges     []*types.Func
	heldCalls []heldCall
}

// reentrantMutex reports intra-package calls made while holding a sync.Mutex or
// sync.RWMutex field whose callee transitively acquires Lock or RLock on that
// same field. Go mutexes are not re-entrant, and recursive RLock deadlocks as
// soon as a writer waits on Lock.
func reentrantMutex(p *pass) {
	summaries := map[*types.Func]*funcLockSummary{}
	var order []*types.Func

	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fnDecl, ok := decl.(*ast.FuncDecl)
			if !ok || fnDecl.Body == nil {
				continue
			}
			fnObj, ok := p.pkg.Info.Defs[fnDecl.Name].(*types.Func)
			if !ok {
				continue
			}
			summaries[fnObj] = summarizeFuncLocks(p, fnDecl.Body)
			order = append(order, fnObj)
		}
	}

	propagateTransitiveLocks(order, summaries)

	for _, fnObj := range order {
		sum := summaries[fnObj]
		for _, hc := range sum.heldCalls {
			target := summaries[hc.callee]
			if target == nil {
				continue
			}
			for _, mu := range hc.held {
				if target.locks[mu] {
					p.report(hc.pos, "call to %s re-acquires %s while it is already held; split out an unlocked helper so the mutex is acquired once", hc.callee.Name(), mu.Name())
					break
				}
			}
		}
	}
}

func propagateTransitiveLocks(order []*types.Func, summaries map[*types.Func]*funcLockSummary) {
	changed := true
	for changed {
		changed = false
		for _, fn := range order {
			sum := summaries[fn]
			for _, calleeFn := range sum.edges {
				target := summaries[calleeFn]
				if target == nil {
					continue
				}
				for mu := range target.locks {
					if !sum.locks[mu] {
						sum.locks[mu] = true
						changed = true
					}
				}
			}
		}
	}
}

func summarizeFuncLocks(p *pass, body *ast.BlockStmt) *funcLockSummary {
	sum := &funcLockSummary{locks: map[*types.Var]bool{}}
	held := map[*types.Var]bool{}
	walkBlockLocks(p, body.List, held, sum)
	return sum
}

func walkBlockLocks(p *pass, stmts []ast.Stmt, held map[*types.Var]bool, sum *funcLockSummary) {
	for _, stmt := range stmts {
		if mu, isLock := lockUnlockStmt(p, stmt); mu != nil {
			if isLock {
				held[mu] = true
				sum.locks[mu] = true
			} else {
				delete(held, mu)
			}
			continue
		}
		if _, ok := stmt.(*ast.DeferStmt); ok {
			continue
		}
		inspectStmtForHeldCalls(p, stmt, held, sum)
	}
}

func inspectStmtForHeldCalls(p *pass, stmt ast.Stmt, held map[*types.Var]bool, sum *funcLockSummary) {
	ast.Inspect(stmt, func(node ast.Node) bool {
		if _, isDefer := node.(*ast.DeferStmt); isDefer {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if mu, isLock := lockUnlockCall(p, call); mu != nil && isLock {
			sum.locks[mu] = true
			return true
		}
		fn := callee(p.pkg.Info, call)
		if fn == nil || fn.Pkg() != p.pkg.Types {
			return true
		}
		sum.edges = append(sum.edges, fn)
		if len(held) > 0 {
			snapshot := make([]*types.Var, 0, len(held))
			for mu := range held {
				snapshot = append(snapshot, mu)
			}
			sum.heldCalls = append(sum.heldCalls, heldCall{pos: call.Pos(), callee: fn, held: snapshot})
		}
		return true
	})
}

func lockUnlockStmt(p *pass, stmt ast.Stmt) (*types.Var, bool) {
	exprStmt, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return nil, false
	}
	call, ok := ast.Unparen(exprStmt.X).(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	return lockUnlockCall(p, call)
}

func lockUnlockCall(p *pass, call *ast.CallExpr) (*types.Var, bool) {
	fn := callee(p.pkg.Info, call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "sync" {
		return nil, false
	}
	isLock := fn.Name() == "Lock" || fn.Name() == "RLock"
	isUnlock := fn.Name() == "Unlock" || fn.Name() == "RUnlock"
	if !isLock && !isUnlock {
		return nil, false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, false
	}
	return mutexFieldVar(p.pkg.Info, sel.X), isLock
}

func mutexFieldVar(info *types.Info, expr ast.Expr) *types.Var {
	expr = ast.Unparen(expr)
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if selection, ok := info.Selections[sel]; ok {
			if v, ok := selection.Obj().(*types.Var); ok && isSyncMutexType(v.Type()) {
				return v
			}
		}
		if v, ok := info.Uses[sel.Sel].(*types.Var); ok && isSyncMutexType(v.Type()) {
			return v
		}
	}
	if id, ok := expr.(*ast.Ident); ok {
		if v, ok := info.Uses[id].(*types.Var); ok && isSyncMutexType(v.Type()) {
			return v
		}
	}
	return nil
}

func isSyncMutexType(t types.Type) bool {
	if t == nil {
		return false
	}
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "sync" {
		return false
	}
	name := named.Obj().Name()
	return name == "Mutex" || name == "RWMutex"
}

// aliveInCleanupWrites reports SQL or HTTP outbound operations inside defer
// blocks or `case <-ctx.Done():` branches that reuse an outer request/task
// context without detaching cancellation via context.WithoutCancel.
func aliveInCleanupWrites(p *pass) {
	for _, file := range p.pkg.Files {
		for _, decl := range file.Decls {
			fnDecl, ok := decl.(*ast.FuncDecl)
			if !ok || fnDecl.Body == nil {
				continue
			}
			outerCtx := outerContextVars(p.pkg.Info, fnDecl)
			if len(outerCtx) == 0 {
				continue
			}
			ast.Inspect(fnDecl.Body, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.DeferStmt:
					checkDetachedCleanupCalls(p, n.Call, outerCtx)
					return false
				case *ast.CommClause:
					if isCtxDoneComm(p.pkg.Info, n.Comm, outerCtx) {
						for _, st := range n.Body {
							checkDetachedCleanupCalls(p, st, outerCtx)
						}
					}
				}
				return true
			})
		}
	}
}

func outerContextVars(info *types.Info, fn *ast.FuncDecl) map[types.Object]bool {
	out := map[types.Object]bool{}
	if fn.Type.Params == nil {
		return out
	}
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if obj := info.Defs[name]; obj != nil && isContextType(obj.Type()) {
				out[obj] = true
			}
		}
	}
	return out
}

func isCtxDoneComm(info *types.Info, comm ast.Stmt, outerCtx map[types.Object]bool) bool {
	var recv *ast.UnaryExpr
	switch st := comm.(type) {
	case *ast.ExprStmt:
		recv, _ = ast.Unparen(st.X).(*ast.UnaryExpr)
	case *ast.AssignStmt:
		if len(st.Rhs) == 1 {
			recv, _ = ast.Unparen(st.Rhs[0]).(*ast.UnaryExpr)
		}
	}
	if recv == nil || recv.Op != token.ARROW {
		return false
	}
	call, ok := ast.Unparen(recv.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Done" {
		return false
	}
	id, ok := ast.Unparen(sel.X).(*ast.Ident)
	return ok && outerCtx[info.Uses[id]]
}

func checkDetachedCleanupCalls(p *pass, root ast.Node, outerCtx map[types.Object]bool) {
	ast.Inspect(root, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn := callee(p.pkg.Info, call)
		if isFunc(fn, "context", "WithoutCancel") {
			return false
		}
		if !isCleanupPersistenceFunc(fn) || len(call.Args) == 0 {
			return true
		}
		if id, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok && outerCtx[p.pkg.Info.Uses[id]] {
			p.report(call.Pos(), "%s uses outer context %s inside cleanup or cancellation handling; detach with context.WithoutCancel and a bounded timeout", fn.Name(), id.Name)
		}
		return true
	})
}

func isCleanupPersistenceFunc(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	switch fn.Pkg().Path() {
	case "database/sql":
		switch fn.Name() {
		case "ExecContext", "QueryContext", "QueryRowContext", "BeginTx":
			return true
		}
	case "net/http":
		return fn.Name() == "NewRequestWithContext"
	}
	return false
}
