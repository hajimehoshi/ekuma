// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/types"
	"maps"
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
// exported cache-mutation methods, and that every exported heap function accepting
// *PropCache or *GlobalCache takes *RealmPart as its first parameter.
func TestInlineCacheBoundary(t *testing.T) {
	t.Parallel()
	allowedMethods := map[string]map[string]bool{
		"PropCache": {
			"Entry":      true,
			"EntryPoly":  true,
			"First":      true,
			"LookupRead": true,
			"Overflow":   true,
			"Second":     true,
		},
		"CacheEntry": {
			"AddTo":                 true,
			"AddedShape":            true,
			"DirectArity":           true,
			"Epoch":                 true,
			"FinalShape":            true,
			"Getter":                true,
			"InstanceProto":         true,
			"InstanceShape":         true,
			"InstanceofConstructor": true,
			"Kind":                  true,
			"OwnValue":              true,
			"Ref":                   true,
			"Setter":                true,
			"Shape":                 true,
			"SimpleConstructor":     true,
			"Slot":                  true,
		},
		"GlobalCache": {
			"Holder": true,
			"Ref":    true,
			"Shape":  true,
		},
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

		propCachePtr := types.NewPointer(prog.typ(t, "PropCache"))
		globalCachePtr := types.NewPointer(prog.typ(t, "GlobalCache"))
		realmPartPtr := types.NewPointer(prog.typ(t, "RealmPart"))

		scope := prog.typ(t, "PropCache").Obj().Pkg().Scope()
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
	})
}
