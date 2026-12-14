// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !ekumavalidate

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/storage"
)

type execChecks struct{}

func (ag *agent) enterChecks() {}

func (ag *agent) leaveChecks() {}

func (ag *agent) checkStep(fp *storage.FuncProto, pc int, regs []storage.Value) {}

func (ag *agent) checkActive(fp *storage.FuncProto) {}

func (ag *agent) moveStack() {}

func (ag *agent) abandonStack() {}

func (ag *agent) checkIdleStack() {}

func checkClearedStack([]storage.Value) {}

func (ag *agent) holdStack() {}

func (ag *agent) holdArgs(args []storage.Value) int {
	return 0
}

func (ag *agent) releaseArgs(n int) {}

func (c *execChecks) forget(int) {}

func (c *execChecks) observeSteps(func(*storage.FuncProto, int)) {}

func (cx *ExecutionContext) checkReadHit(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Value) {
}

func (cx *ExecutionContext) checkEntryRead(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkRememberedRead(storage.Value, *storage.Object, *storage.Object, storage.Prop) {
}

func (cx *ExecutionContext) checkGetterHit(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Object) {
}

func (cx *ExecutionContext) checkOwnGetterHit(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Object, int32) {
}

func (cx *ExecutionContext) checkLengthHit(*storage.FuncProto, int, storage.Value, float64) {}

func (cx *ExecutionContext) checkTypedArrayLengthHit(*storage.FuncProto, int, storage.Value, float64) {
}

func (cx *ExecutionContext) checkStoreHit(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Object, int32) {
}

func (cx *ExecutionContext) checkAddHit(*storage.FuncProto, int, *storage.Object, *storage.Object, *storage.Shape) {
}

func (cx *ExecutionContext) checkDefineHit(*storage.FuncProto, int, *storage.Object, *storage.Object, *storage.Shape) {
}

func (cx *ExecutionContext) checkSetterHit(*storage.FuncProto, int, storage.Value, *storage.Object, *storage.Object) {
}

func (cx *ExecutionContext) checkGlobalExists(*storage.FuncProto, int, *storage.Object, *storage.GlobalCache) {
}

func (cx *ExecutionContext) checkGlobalHit(*storage.FuncProto, int, *storage.Object, *storage.GlobalCache, bool) {
}

func (cx *ExecutionContext) checkInstanceofHit(*storage.FuncProto, int, storage.Value, *storage.Object, int32, bool) {
}

func (cx *ExecutionContext) checkInstanceShape(*storage.FuncProto, int, *storage.Object, *storage.RealmPart, *storage.Shape) {
}

func (cx *ExecutionContext) checkReturnedProperty(*storage.FuncProto, storage.Value, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafBasic(*storage.FuncProto, *storage.Object) {}

func (cx *ExecutionContext) checkLeafParamProp(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafParamInstanceof(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, bool) {
}

func (cx *ExecutionContext) checkLeafThisPropLength(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry, *storage.Object) {
}

func (cx *ExecutionContext) checkLeafThisPropIndex(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropSetGlobal(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropBitGlobal(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropSetConst(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropBitOrEqGlobal(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropCmpGlobalProp(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry, storage.Value, *storage.Object, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkLeafThisPropSelect(*storage.FuncProto, *storage.Object, storage.Value, *storage.Object, *storage.CacheEntry, storage.Value, *storage.Object, *storage.CacheEntry, bool, *storage.CacheEntry) {
}

func (cx *ExecutionContext) checkSimpleCtorInstance(*storage.FuncProto, int, *storage.FuncProto, *storage.Object, *storage.Shape, *storage.Object, *storage.Shape, *storage.Object) {
}

func (cx *ExecutionContext) checkForwardCtor(*storage.FuncProto, int, *storage.FuncProto, *storage.Shape, *storage.Object, *storage.Object, *storage.Object, *storage.Shape, *storage.Object) {
}

func (cx *ExecutionContext) checkSimpleNewWrapper(*storage.FuncProto, *storage.Object, *storage.Object, *storage.FuncProto, *storage.Shape, *storage.Shape, *storage.Object) {
}

func (cx *ExecutionContext) checkAppend(*storage.Object) {}

func (cx *ExecutionContext) checkObjectAppend(*storage.Object) {}

const validateExec = storage.ValidateExec
