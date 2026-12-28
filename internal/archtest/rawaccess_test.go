// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"testing"
)

// rawStoreCalls lists the interpreter's raw writes and accesses to writable storage.
var rawStoreCalls = map[string]map[string]int{
	"ExtendElems":  {"agent.execFast": 8},
	"ExtendNums":   {"agent.execFast": 8},
	"ExtendInts":   {"agent.execFast": 6},
	"ExtendSlots":  {"agent.execFast": 2},
	"ElemRef":      {"agent.execFast": 10},
	"SetElem":      {"agent.execFast": 11},
	"SetNum":       {"agent.execFast": 22},
	"SetInt":       {"agent.execFast": 14},
	"SetLength":    {"agent.exec": 1, "agent.execFast": 15},
	"SetShape":     {"agent.exec": 2, "agent.execFast": 2},
	"SetSlot":      {"agent.execFast": 7},
	"SetNumSlot":   {"agent.execFast": 6},
	"Nums":         {"agent.exec": 1, "agent.execFast": 15},
	"Ints":         {"agent.exec": 1, "agent.execFast": 8},
	"SlotRef":      {"agent.execFast": 8},
	"TailBuf":      {"agent.execFast": 1},
	"DequeBuf":     {"agent.execFast": 1},
	"SetBufText":   {"agent.execFast": 2},
	"SetDequeText": {"agent.execFast": 2},
}

// rawLoadMethods are the other methods.
var rawLoadMethods = []string{"BoxedElemCount", "BoxedElemRoom", "Elem", "ElemsShared", "Ext", "HasWritableNums", "Int", "IsPacked", "IsPackedInts", "IsPackedNums", "Num", "PackedElemCount", "PackedElemRoom", "NumSlot", "Slot", "SlotCount"}

// unguardedUses are the operations of heap that skip the checks of the property operations,
// with the functions outside heap that use them and how often they do.
var unguardedUses = map[string]map[string]int{
	"CacheEntry.AddTo": {
		"ExecutionContext.definePublicField": 1,
		"agent.exec":                         2,
	},
	"CacheEntry.OwnValue": {
		"ExecutionContext.GetVCached": 1,
		"agent.execQuiet":             1,
	},
	"ObjectAccessorAt": {
		"ExecutionContext.GetVCached":     1,
		"ExecutionContext.getOwnProperty": 1,
		"ExecutionContext.setNamed":       1,
		"agent.exec":                      1,
	},
	"ObjectAppendElem": {
		"agent.exec": 2,
	},
	"ObjectFreezeLength": {
		"ExecutionContext.defineArrayLength": 1,
		"agent.execClassDecorateImportOp":    1,
	},
	"ObjectGrowLength": {
		"ExecutionContext.setArrayLength": 1,
	},
	"ObjectInitBinding": {
		"ExecutionContext.initGlobalLex": 1,
	},
	"ObjectPushElement": {
		"ExecutionContext.arrayAppend": 1,
		"ExecutionContext.arrayHole":   1,
	},
	"ObjectSetArrayIndex": {
		"ExecutionContext.newIndexString": 1,
	},
	"ObjectSlotValue": {
		"ExecutionContext.getGlobal":         1,
		"ExecutionContext.getGlobalLexical":  1,
		"ExecutionContext.getIndex":          1,
		"ExecutionContext.getOwnProperty":    1,
		"ExecutionContext.lookupPrivate":     1,
		"ExecutionContext.readPendingGlobal": 1,
		"ExecutionContext.setGlobal":         1,
		"ExecutionContext.setPrivate":        1,
	},
	"ObjectStoreElement": {
		"ExecutionContext.setIndex":   1,
		"ExecutionContext.storeValue": 1,
	},
	"ObjectStoreMapped": {
		"ExecutionContext.defineMappedArgument": 1,
	},
	"PollerTruncateElements": {
		"ExecutionContext.setArrayLength": 1,
		"ExecutionContext.truncateArray":  1,
	},
	"RealmAddMappedElement": {
		"ExecutionContext.newArguments": 1,
	},
	"RealmCacheAbsent": {
		"ExecutionContext.getNamed": 1,
	},
	"RealmCacheGlobalSlot": {
		"ExecutionContext.getGlobal":        1,
		"ExecutionContext.getGlobalLexical": 1,
		"ExecutionContext.setGlobal":        2,
	},
	"SpaceRemove": {
		"ExecutionContext.deleteMappedArgument": 1,
		"ExecutionContext.deleteOwnSlot":        1,
		"ExecutionContext.setArrayLength":       1,
	},
}

// TestUnguardedOperations tests that the functions outside heap that use the operations in
// unguardedUses are those listed there. It does not see a function value made from an operation
// in heap.
func TestUnguardedOperations(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var checks []useCountCheck
		for _, name := range slices.Sorted(maps.Keys(unguardedUses)) {
			checks = append(checks, useCountCheck{
				what: "use of " + name,
				objs: prog.function(t, name),
				want: useCounts{
					"": unguardedUses[name],
				},
			})
		}
		prog.checkUseCountsBatch(t, checks, func(p *checkedPackage) bool {
			return p.path == storagePath
		})
	})
}

// TestRawAccess tests that only the interpreter uses heap.Raw, apart from the files that check the
// others in the ekumavalidate build, and how often it stores through it.
func TestRawAccess(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		prog.checkUses(t, useRule{
			what:         "raw access to an object",
			objs:         prog.function(t, "ObjectRaw"),
			owners:       []string{"agent.exec", "agent.execFast", "agent.trySimpleNewWrapper"},
			skipValidate: true,
		})
		methods := map[string]bool{}
		for m := range prog.typ(t, "Raw").Methods() {
			methods[m.Name()] = true
		}
		var checks []useCountCheck
		for _, name := range slices.Sorted(maps.Keys(rawStoreCalls)) {
			checks = append(checks, useCountCheck{
				what: "call of Raw." + name,
				objs: prog.function(t, "Raw."+name),
				want: useCounts{
					"fast or slow interpreter": rawStoreCalls[name],
				},
			})
			delete(methods, name)
		}
		prog.checkUseCountsBatch(t, checks, nil)
		for _, name := range rawLoadMethods {
			delete(methods, name)
		}
		for _, name := range slices.Sorted(maps.Keys(methods)) {
			t.Errorf("Raw.%s is in neither list", name)
		}
	})
}

// TestInlineCacheBoundary checks that PropCache, CacheEntry, and GlobalCache expose no
// exported cache-mutation methods, that every exported heap function accepting *PropCache or
// *GlobalCache takes *RealmPart as its first parameter, and that all non-test writes, field
// address-taking, and non-empty struct literals for inline-cache types are confined to the
// designated gate methods in internal/runtime/internal/heap/inlinecache.go.
func TestInlineCacheBoundary(t *testing.T) {
	t.Parallel()
	allowedMethods := map[string]map[string]bool{
		"PropCache": {
			"EntryAt":           true,
			"EntryPolyAt":       true,
			"FirstAt":           true,
			"FirstOwnFast":      true,
			"HasEntries":        true,
			"HasSimpleCtor":     true,
			"InstanceofEntryAt": true,
			"LookupRead":        true,
			"NewSiteAt":         true,
			"OwnFirstFast":      true,
			"OwnSecondFast":     true,
			"Poly":              true,
			"SecondAt":          true,
			"SecondOwnFast":     true,
			"SimpleCtorAt":      true,
		},
		"OwnEntry": {
			"IsOwn":    true,
			"IsOwnNum": true,
			"Shape":    true,
			"Slot":     true,
		},
		"CacheEntry": {
			"AddTo":             true,
			"AddedShape":        true,
			"AsOwn":             true,
			"DirectArity":       true,
			"FinalShape":        true,
			"Getter":            true,
			"InstanceProto":     true,
			"InstanceShape":     true,
			"IsInstanceofFor":   true,
			"Kind":              true,
			"OwnValue":          true,
			"Ref":               true,
			"Setter":            true,
			"Shape":             true,
			"SimpleConstructor": true,
			"Slot":              true,
		},
		"GlobalCache": {
			"Holder": true,
			"Ref":    true,
			"Shape":  true,
		},
	}
	allowedWriters := map[string]bool{
		"RealmPart.writeFirst":         true,
		"RealmPart.writeSecond":        true,
		"RealmPart.writeInstanceShape": true,
		"RealmPart.clearSimpleCtor":    true,
		"RealmPart.clearPropCache":     true,
		"RealmPart.clearGlobalCache":   true,
		"RealmPart.prunePropCache":     true,
		"RealmPart.writeGlobal":        true,
		"RealmPart.rememberRead":       true,
		"cacheOverflow.setSlot":        true,
		"FuncProto.CorruptCaches":      true,
	}
	allowedFieldAddr := map[string]bool{
		"PropCache.EntryAt":           true,
		"PropCache.FirstAt":           true,
		"PropCache.FirstOwnFast":      true,
		"PropCache.InstanceofEntryAt": true,
		"PropCache.NewSiteAt":         true,
		"PropCache.OwnFirstFast":      true,
		"PropCache.OwnSecondFast":     true,
		"PropCache.SecondAt":          true,
		"PropCache.SecondOwnFast":     true,
		"PropCache.SimpleCtorAt":      true,
		"cacheOverflow.At":            true,
		"cacheOverflow.EntryOwnFast":  true,
		"FuncProto.CorruptCaches":     true,
	}
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		for _, typeName := range slices.Sorted(maps.Keys(allowedMethods)) {
			allow := allowedMethods[typeName]
			seen := map[string]bool{}
			for m := range prog.typ(t, typeName).Methods() {
				if !m.Exported() {
					continue
				}
				seen[m.Name()] = true
				if !allow[m.Name()] {
					t.Errorf("heap.%s.%s is an unexpected exported method (inline cache mutations must go through RealmPart)", typeName, m.Name())
				}
			}
			for _, name := range slices.Sorted(maps.Keys(allow)) {
				if !seen[name] {
					t.Errorf("heap.%s.%s is listed in TestInlineCacheBoundary allowlist but does not exist", typeName, name)
				}
			}
		}

		propCacheType := prog.typ(t, "PropCache")
		cacheEntryType := prog.typ(t, "CacheEntry")
		globalCacheType := prog.typ(t, "GlobalCache")
		cacheOverflowType := prog.typ(t, "cacheOverflow")
		propCachePtr := types.NewPointer(propCacheType)
		globalCachePtr := types.NewPointer(globalCacheType)
		realmPartPtr := types.NewPointer(prog.typ(t, "RealmPart"))

		scope := propCacheType.Obj().Pkg().Scope()
		for _, name := range scope.Names() {
			fn, ok := scope.Lookup(name).(*types.Func)
			if !ok || !fn.Exported() {
				continue
			}
			sig := fn.Signature()
			params := sig.Params()
			takesCache := false
			for v := range params.Variables() {
				pt := v.Type()
				if types.Identical(pt, propCachePtr) || types.Identical(pt, globalCachePtr) {
					takesCache = true
					break
				}
			}
			if !takesCache {
				continue
			}
			if params.Len() == 0 || !types.Identical(params.At(0).Type(), realmPartPtr) {
				t.Errorf("heap.%s accepts *PropCache or *GlobalCache without taking *RealmPart as its first parameter", fn.Name())
			}
		}

		cacheTypes := map[*types.Named]bool{
			propCacheType:     true,
			cacheEntryType:    true,
			globalCacheType:   true,
			cacheOverflowType: true,
		}
		cacheFields := map[types.Object]bool{}
		for ct := range cacheTypes {
			for f := range ct.Underlying().(*types.Struct).Fields() {
				cacheFields[f] = true
			}
		}
		isCacheType := func(typ types.Type) *types.Named {
			if typ == nil {
				return nil
			}
			if named, ok := types.Unalias(typ).(*types.Named); ok && cacheTypes[named.Origin()] {
				return named.Origin()
			}
			return nil
		}
		mutatesCache := func(p *checkedPackage, e ast.Expr) bool {
			for {
				switch x := e.(type) {
				case *ast.ParenExpr:
					e = x.X
				case *ast.SelectorExpr:
					if cacheFields[used(p.info.Uses[x.Sel])] || isCacheType(p.info.TypeOf(x)) != nil {
						return true
					}
					e = x.X
				case *ast.StarExpr:
					if isCacheType(p.info.TypeOf(x)) != nil {
						return true
					}
					e = x.X
				case *ast.IndexExpr:
					if isCacheType(p.info.TypeOf(x)) != nil {
						return true
					}
					e = x.X
				case *ast.SliceExpr:
					e = x.X
				case *ast.Ident:
					return isCacheType(p.info.TypeOf(x)) != nil
				default:
					return false
				}
			}
		}
		takesCacheFieldAddr := func(p *checkedPackage, e ast.Expr) bool {
			for {
				switch x := e.(type) {
				case *ast.ParenExpr:
					e = x.X
				case *ast.SelectorExpr:
					if cacheFields[used(p.info.Uses[x.Sel])] {
						return true
					}
					e = x.X
				case *ast.IndexExpr:
					e = x.X
				case *ast.SliceExpr:
					e = x.X
				default:
					return false
				}
			}
		}
		funcOwnerName := func(p *checkedPackage, decl *ast.FuncDecl) string {
			obj, ok := p.info.Defs[decl.Name].(*types.Func)
			if !ok {
				return decl.Name.Name
			}
			recv := obj.Signature().Recv()
			if recv == nil {
				return obj.Name()
			}
			rt := recv.Type()
			if ptr, ok := rt.(*types.Pointer); ok {
				rt = ptr.Elem()
			}
			if named, ok := rt.(*types.Named); ok {
				return named.Obj().Name() + "." + obj.Name()
			}
			return obj.Name()
		}

		seenWriters := map[string]bool{}
		seenFieldAddr := map[string]bool{}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			for _, file := range p.files {
				isInlineCacheFile := p.path == storagePath && filepath.Base(p.fset.Position(file.Pos()).Filename) == "inlinecache.go"
				inspectDecl := func(node ast.Node, owner string) {
					ast.Inspect(node, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.AssignStmt:
							for _, lhs := range n.Lhs {
								if n.Tok == token.DEFINE {
									if _, ok := ast.Unparen(lhs).(*ast.Ident); ok {
										continue
									}
								}
								if mutatesCache(p, lhs) {
									if isInlineCacheFile && allowedWriters[owner] {
										seenWriters[owner] = true
									} else {
										t.Errorf("%v: inline cache write in %s must go through a RealmPart gate in inlinecache.go", p.fset.Position(lhs.Pos()), owner)
									}
								}
							}
						case *ast.IncDecStmt:
							if mutatesCache(p, n.X) {
								if isInlineCacheFile && allowedWriters[owner] {
									seenWriters[owner] = true
								} else {
									t.Errorf("%v: inline cache mutation in %s must go through a RealmPart gate in inlinecache.go", p.fset.Position(n.Pos()), owner)
								}
							}
						case *ast.UnaryExpr:
							if n.Op == token.AND && takesCacheFieldAddr(p, n.X) {
								if isInlineCacheFile && allowedFieldAddr[owner] {
									seenFieldAddr[owner] = true
								} else {
									t.Errorf("%v: taking address of inline cache field in %s is forbidden outside allowed inlinecache.go accessors", p.fset.Position(n.Pos()), owner)
								}
							}
						case *ast.CompositeLit:
							if len(n.Elts) == 0 {
								return true
							}
							ct := isCacheType(p.info.TypeOf(n))
							if ct == nil {
								return true
							}
							if ct == propCacheType || ct == cacheOverflowType {
								t.Errorf("%v: non-empty %s literal in %s is forbidden", p.fset.Position(n.Pos()), ct.Obj().Name(), owner)
							} else if !isInlineCacheFile {
								t.Errorf("%v: non-empty %s literal in %s is forbidden outside inlinecache.go", p.fset.Position(n.Pos()), ct.Obj().Name(), owner)
							}
						}
						return true
					})
				}
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.FuncDecl:
						inspectDecl(d, funcOwnerName(p, d))
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							if vs, ok := spec.(*ast.ValueSpec); ok {
								inspectDecl(vs, vs.Names[0].Name)
							}
						}
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(allowedWriters)) {
			if !seenWriters[name] {
				t.Errorf("inlinecache.go writer %s is listed in TestInlineCacheBoundary allowlist but performed no cache write", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(allowedFieldAddr)) {
			if !seenFieldAddr[name] {
				t.Errorf("inlinecache.go accessor %s is listed in TestInlineCacheBoundary allowlist but took no cache field address", name)
			}
		}
	})
}
