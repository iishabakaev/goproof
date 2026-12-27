package concrete

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"math/big"
	"strconv"

	"github.com/iishabakaev/goproof/internal/subset"
)

const maxIterations = 1 << 20

var ErrReplayLimit = errors.New("loop replay iteration limit exceeded")

// An allocation itself only creates a sparse, zero-initialized object.
// Dense storage is reserved only for loops that fit the replay budget.
type localSlice struct {
	length int64
	sparse map[int64]int64
	dense  []int64
}

func (s *localSlice) get(i int64) int64 {
	if s.dense != nil {
		return s.dense[i]
	}
	return s.sparse[i]
}

func (s *localSlice) set(i, v int64) {
	if s.dense != nil {
		s.dense[i] = v
	} else {
		s.sparse[i] = v
	}
}

func (e evaluator) allocate(p subset.Place, call *ast.CallExpr) error {
	v, err := e.expr(call.Args[1])
	if err != nil {
		return err
	}
	n := v.n.Int64()
	m := e.memory
	id := int64(len(m.values) + len(m.locals) + 1)
	if err := e.record(Access{Pos: call.Pos(), Local: subset.Allocate, Source: id, Length: n, Failed: n < 0}); err != nil {
		return err
	}
	if n > subset.AllocationLimit(e.fn.Package.TypesSizes) {
		return fmt.Errorf("allocation outside checked size limit")
	}
	if m.locals == nil {
		m.locals = make(map[int64]*localSlice)
	}
	m.locals[id] = &localSlice{length: n, sparse: make(map[int64]int64)}
	if p.Root != nil {
		e.vars[p] = operand{kind: subset.Reference, ref: id}
	}
	return nil
}

type address struct {
	pos           token.Pos
	source, index int64
	slice         *localSlice
}

func (e evaluator) address(cell *ast.IndexExpr) (address, error) {
	base, err := e.expr(cell.X)
	if err != nil {
		return address{}, err
	}
	i, err := e.expr(cell.Index)
	if err != nil {
		return address{}, err
	}
	s := e.memory.locals[base.ref]
	if s == nil {
		return address{}, fmt.Errorf("nonlocal slice destination")
	}
	return address{cell.Lbrack, base.ref, i.n.Int64(), s}, nil
}

func (a address) access(value int64, iteration string) Access {
	op := subset.Store
	if iteration != "" {
		op = subset.LoopStore
	}
	return Access{Pos: a.pos, Source: a.source, Index: strconv.FormatInt(a.index, 10),
		Length: a.slice.length, Failed: a.index < 0 || a.index >= a.slice.length,
		Local: op, Iteration: iteration, Value: value}
}

// Execute the source loop without consulting the symbolic fill or jumping
// to the candidate's iteration. The trace compresses consecutive successful
// stores into the last attempt. No other events are allowed in the body.
func (e evaluator) loop(stmt ast.Stmt) error {
	var body *ast.BlockStmt
	var counter subset.Place
	var cond ast.Expr
	var limit int64
	switch s := stmt.(type) {
	case *ast.RangeStmt:
		base, err := e.expr(s.X)
		if err != nil {
			return err
		}
		limit = e.length(base)
		counter, _ = subset.Destination(s.Key, e.info)
		body = s.Body
	case *ast.ForStmt:
		init := s.Init.(*ast.AssignStmt)
		if err := e.assign(init.Lhs, init.Rhs); err != nil {
			return err
		}
		post := s.Post.(*ast.IncDecStmt)
		if post.Tok != token.INC {
			return fmt.Errorf("invalid loop increment")
		}
		counter, _ = subset.Destination(post.X, e.info)
		cond, body = s.Cond, s.Body
	}
	store := body.List[0].(*ast.AssignStmt)
	cell := ast.Unparen(store.Lhs[0]).(*ast.IndexExpr)
	var last address
	var step, value int64
	for j := int64(0); ; j++ {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if cond == nil {
			if j >= limit {
				break
			}
			e.vars[counter] = e.integer(big.NewInt(j))
		} else {
			test, err := e.expr(cond)
			if err != nil {
				return err
			}
			if !test.b {
				break
			}
		}
		step = e.vars[counter].n.Int64()
		a, err := e.address(cell)
		if err != nil {
			return err
		}
		rhs, err := e.expr(store.Rhs[0])
		if err != nil {
			return err
		}
		last, value = a, rhs.n.Int64()
		s := a.slice
		if a.index < 0 || a.index >= s.length {
			return e.record(a.access(value, strconv.FormatInt(step, 10)))
		}
		if e.memory.iterations >= maxIterations || s.dense == nil && s.length > maxIterations-e.memory.iterations {
			return ErrReplayLimit
		}
		if s.dense == nil {
			s.dense = make([]int64, s.length)
			for k, v := range s.sparse {
				s.dense[k] = v
			}
			s.sparse = nil
		}
		s.set(a.index, value)
		e.memory.iterations++
		if cond != nil {
			e.vars[counter] = e.integer(big.NewInt(step + 1))
		}
	}
	if last.slice != nil {
		return e.record(last.access(value, strconv.FormatInt(step, 10)))
	}
	return nil
}
