package cal

import "testing"

// Task 1.3: NAV 2017 system enum/Option type names must be known builtins so that
// CAL005 never prefixes them before '::' (ACTION::LookupOK must survive).
func TestSystemEnumTypesAreGlobalBuiltins(t *testing.T) {
	for _, name := range []string{
		"ACTION", "Datatype", "EXECUTIONMODE", "REPORTFORMAT",
		"securityfilter", "TEXTENCODING", "TransactionType", "OBJECTTYPE",
		"TESTPERMISSIONS", "CLIENTTYPE", "DATEORDER", "FORM",
		"TABLECONNECTIONTYPE", "NOTIFICATIONSCOPE", "DEFAULTLAYOUT",
		"DATACLASSIFICATION", "EXECUTIONCONTEXT", "FIELDCLASS", "FIELDTYPE",
		"TRANSACTIONMODEL", "VERBOSITY", "DATAERROR", "TEXTFORMAT",
	} {
		if !IsGlobalBuiltin(name) {
			t.Errorf("IsGlobalBuiltin(%q) = false, want true", name)
		}
	}
}

func TestNewGlobalBuiltinsAndInvariants(t *testing.T) {
	zeroArg := []string{
		"GLOBALLANGUAGE", "WINDOWSLANGUAGE", "USERSECURITYID", "SERVICEINSTANCEID",
		"ENCRYPTIONENABLED", "TENANTID", "COMMANDLINE", "CONTEXTURL",
		"CREATEENCRYPTIONKEY", "DELETEENCRYPTIONKEY", "ENCRYPTIONKEYEXISTS",
		"ISSERVICETIER", "OSVERSION", "SYNCHRONIZEALLLOGINS",
	}
	for _, name := range zeroArg {
		if !IsGlobalBuiltin(name) {
			t.Errorf("IsGlobalBuiltin(%q) = false, want true", name)
		}
		if !IsZeroArgGlobalBuiltin(name) {
			t.Errorf("IsZeroArgGlobalBuiltin(%q) = false, want true", name)
		}
		// Case-insensitivity.
		if !IsGlobalBuiltin(lowerASCII(name)) || !IsZeroArgGlobalBuiltin(lowerASCII(name)) {
			t.Errorf("lowercase %q not recognized as builtin", name)
		}
	}

	nArgOrObject := []string{
		"ISNULL", "COPYSTREAM", "ROUNDDATETIME", "BINDSUBSCRIPTION", "UNBINDSUBSCRIPTION",
		"GETDOTNETTYPE", "CANLOADTYPE", "CREATE", "ENCRYPT", "DECRYPT",
		"REGISTERTABLECONNECTION", "PRODUCTNAME", "NAVAPP",
		// Remaining new globals from the contract.
		"EXPORTENCRYPTIONKEY", "GETDEFAULTTABLECONNECTION", "HASTABLECONNECTION",
		"IMPORTENCRYPTIONKEY", "ISSESSIONACTIVE", "SENDTRACETAG", "SETDEFAULTTABLECONNECTION",
		"SETREPORTDEFAULTLAYOUT", "SYNCHRONIZESINGLELOGIN", "UNREGISTERTABLECONNECTION",
		"VARIANT2DATE", "VARIANT2TIME", "DEBUGGER", "SESSION",
	}
	for _, name := range nArgOrObject {
		if !IsGlobalBuiltin(name) {
			t.Errorf("IsGlobalBuiltin(%q) = false, want true", name)
		}
		if IsZeroArgGlobalBuiltin(name) {
			t.Errorf("IsZeroArgGlobalBuiltin(%q) = true, want false", name)
		}
	}

	// Invariant: every zero-arg global builtin is also a global builtin.
	for k := range ZeroArgGlobalBuiltins {
		if !GlobalBuiltins[k] {
			t.Errorf("invariant violated: ZeroArgGlobalBuiltins[%q] present but GlobalBuiltins[%q] missing", k, k)
		}
	}

	if !IsRecordMethod("FIELDNO") {
		t.Errorf("IsRecordMethod(%q) = false, want true", "FIELDNO")
	}
	if !IsStatementKeyword("FOREACH") {
		t.Errorf("IsStatementKeyword(%q) = false, want true", "FOREACH")
	}
	if !IsStatementKeyword("ASSERTERROR") {
		t.Errorf("IsStatementKeyword(%q) = false, want true", "ASSERTERROR")
	}
	// Case-insensitive keyword/method checks.
	if !IsRecordMethod("fieldno") || !IsStatementKeyword("foreach") || !IsStatementKeyword("Asserterror") {
		t.Errorf("case-insensitive FIELDNO/FOREACH/ASSERTERROR checks failed")
	}

	// Negative cases: similar-looking user names must not be builtins.
	for _, name := range []string{"MyCustomFunc", "GetGlobalLanguage", "UserSecurityCode"} {
		if IsGlobalBuiltin(name) {
			t.Errorf("IsGlobalBuiltin(%q) = true, want false", name)
		}
		if IsZeroArgGlobalBuiltin(name) {
			t.Errorf("IsZeroArgGlobalBuiltin(%q) = true, want false", name)
		}
		if IsRecordMethod(name) {
			t.Errorf("IsRecordMethod(%q) = true, want false", name)
		}
	}
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
