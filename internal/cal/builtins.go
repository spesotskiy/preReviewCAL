package cal

import "strings"

// StatementKeywords are C/AL keywords that CAL033 normalizes to UPPERCASE in code.
var StatementKeywords = map[string]bool{
	"AND":         true,
	"ASSERTERROR": true,
	"BEGIN":       true,
	"CASE":        true,
	"DIV":         true,
	"DO":          true,
	"DOWNTO":      true,
	"ELSE":        true,
	"END":         true,
	"EXIT":        true,
	"FALSE":       true,
	"FOR":         true,
	"FOREACH":     true,
	"IF":          true,
	"IN":          true,
	"MOD":         true,
	"NOT":         true,
	"OF":          true,
	"OR":          true,
	"REPEAT":      true,
	"THEN":        true,
	"TO":          true,
	"TRUE":        true,
	"UNTIL":       true,
	"WHILE":       true,
	"WITH":        true,
	"XOR":         true,
}

// DeclKeywords are C/AL declaration keywords.
var DeclKeywords = map[string]bool{
	"ARRAY":             true,
	"EVENT":             true,
	"INDATASET":         true,
	"LOCAL":             true,
	"OF":                true,
	"PROCEDURE":         true,
	"RUNONCLIENT":       true,
	"SECURITYFILTERING": true,
	"TEMPORARY":         true,
	"VAR":               true,
	"WITHEVENTS":        true,
}

// ZeroArgGlobalBuiltins are global built-in functions in NAV 2017 that take 0 arguments
// and should be written with () under CAL020 (including TODAY() and COMPANYNAME()).
// EXIT is intentionally excluded per user specification.
var ZeroArgGlobalBuiltins = map[string]bool{
	"APPLICATIONPATH":        true,
	"BEEP":                   true,
	"CLEARLASTERROR":         true,
	"COMMANDLINE":            true,
	"COMMIT":                 true,
	"COMPANYNAME":            true,
	"CONTEXTURL":             true,
	"CREATEENCRYPTIONKEY":    true,
	"CREATEGUID":             true,
	"CURRENTCLIENTTYPE":      true,
	"CURRENTDATETIME":        true,
	"CURRENTTRANSACTIONTYPE": true,
	"DEFAULTCLIENTTYPE":      true,
	"DELETEENCRYPTIONKEY":    true,
	"ENCRYPTIONENABLED":      true,
	"ENCRYPTIONKEYEXISTS":    true,
	"GETLASTERRORCALLSTACK":  true,
	"GETLASTERRORCODE":       true,
	"GETLASTERRORTEXT":       true,
	"GLOBALLANGUAGE":         true,
	"GUIALLOWED":             true,
	"ISSERVICETIER":          true,
	"OBJECTID":               true,
	"OSVERSION":              true,
	"SELECTLATESTVERSION":    true,
	"SERIALNUMBER":           true,
	"SERVICEINSTANCEID":      true,
	"SESSIONID":              true,
	"SYNCHRONIZEALLLOGINS":   true,
	"TEMPORARYPATH":          true,
	"TENANTID":               true,
	"TIME":                   true,
	"TODAY":                  true,
	"USERID":                 true,
	"USERSECURITYID":         true,
	"WINDOWSLANGUAGE":        true,
	"WORKDATE":               true,
	"YIELD":                  true,
}

// RecordZeroArgMethods are unambiguous NAV 2017 Record methods that take 0 arguments
// and should be written with () under CAL020.
var RecordZeroArgMethods = map[string]bool{
	"CLEARMARKS":      true,
	"COUNT":           true,
	"COUNTAPPROX":     true,
	"CURRENTKEY":      true,
	"DELETE":          true,
	"DELETEALL":       true,
	"DELETELINKS":     true,
	"FIND":            true,
	"FINDFIRST":       true,
	"FINDLAST":        true,
	"FINDSET":         true,
	"GETFILTERS":      true,
	"GETPOSITION":     true,
	"GETVIEW":         true,
	"HASFILTER":       true,
	"HASLINKS":        true,
	"INIT":            true,
	"INSERT":          true,
	"ISEMPTY":         true,
	"ISTEMPORARY":     true,
	"LOCKTABLE":       true,
	"MARKEDONLY":      true,
	"MODIFY":          true,
	"NEXT":            true,
	"READPERMISSION":  true,
	"RECORDID":        true,
	"RESET":           true,
	"SETRECFILTER":    true,
	"TABLECAPTION":    true,
	"TABLENAME":       true,
	"WRITEPERMISSION": true,
}

// ObjectZeroArgMethods are zero-arg methods on Page/Report/XMLport/Query/File/Dialog/InStream/OutStream/Codeunit.
var ObjectZeroArgMethods = map[string]bool{
	"ACTIVATE":       true,
	"BREAK":          true,
	"CLOSE":          true,
	"EOS":            true,
	"EXPORT":         true,
	"IMPORT":         true,
	"NEWPAGE":        true,
	"QUIT":           true,
	"RUN":            true,
	"RUNMODAL":       true,
	"SKIP":           true,
	"UPDATE":         true,
	"UPDATECONTROLS": true,
}

// TypeMethodSet holds the built-in method names (UPPERCASE) of one NAV object type:
// all methods and the zero-argument subset (prereview bugs #3, task 1).
type TypeMethodSet struct {
	Methods map[string]bool
	ZeroArg map[string]bool
}

func methodSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// BuiltinMethodsByType maps a case-insensitive base type name (as declared in C/AL,
// e.g. "Record", "Codeunit", "Page", "XMLport", system names like "CurrPage") to the
// built-in methods of that object type. CAL033/CAL020 must only uppercase or add ()
// to a member call when the receiver type actually owns that built-in method,
// otherwise user procedures like Codeunit.Count() or Table.Update() get corrupted.
var BuiltinMethodsByType = map[string]TypeMethodSet{
	"record":          {Methods: AllRecordMethods, ZeroArg: RecordZeroArgMethods},
	"rec":             {Methods: AllRecordMethods, ZeroArg: RecordZeroArgMethods},
	"xrec":            {Methods: AllRecordMethods, ZeroArg: RecordZeroArgMethods},
	"codeunit":        {Methods: methodSet("RUN"), ZeroArg: methodSet("RUN")},
	"page":            {Methods: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SETRECORD", "GETRECORD", "SETTABLEVIEW", "GETTABLEVIEW", "LOOKUPMODE", "EDITABLE", "CAPTION", "SAVEASEXCEL", "SAVEASPDF", "SAVEASWORD", "SAVERECORD", "OBJECTID", "URL", "RUNREQUESTPAGE"), ZeroArg: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SAVERECORD")},
	"currpage":        {Methods: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SETRECORD", "GETRECORD", "SETTABLEVIEW", "GETTABLEVIEW", "LOOKUPMODE", "EDITABLE", "CAPTION", "SAVEASEXCEL", "SAVEASPDF", "SAVEASWORD", "SAVERECORD", "OBJECTID", "URL", "RUNREQUESTPAGE"), ZeroArg: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SAVERECORD")},
	"form":            {Methods: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SETRECORD", "GETRECORD", "SETTABLEVIEW", "GETTABLEVIEW", "LOOKUPMODE", "EDITABLE", "CAPTION", "SAVEASEXCEL", "SAVEASPDF", "SAVEASWORD", "SAVERECORD", "OBJECTID", "URL", "RUNREQUESTPAGE"), ZeroArg: methodSet("RUN", "RUNMODAL", "CLOSE", "UPDATE", "UPDATECONTROLS", "ACTIVATE", "SAVERECORD")},
	"report":          {Methods: methodSet("RUN", "RUNMODAL", "RUNREQUESTPAGE", "BREAK", "SKIP", "QUIT", "NEWPAGE", "PREVIEW", "USEREQUESTPAGE", "SETTABLEVIEW", "SAVEASHTML", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD", "SAVEASXML", "OBJECTID", "LANGUAGE", "PAGENO", "TOTALSCAUSEDBY"), ZeroArg: methodSet("RUN", "RUNMODAL", "BREAK", "SKIP", "QUIT", "NEWPAGE", "PREVIEW", "PAGENO")},
	"currreport":      {Methods: methodSet("RUN", "RUNMODAL", "RUNREQUESTPAGE", "BREAK", "SKIP", "QUIT", "NEWPAGE", "PREVIEW", "USEREQUESTPAGE", "SETTABLEVIEW", "SAVEASHTML", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD", "SAVEASXML", "OBJECTID", "LANGUAGE", "PAGENO", "TOTALSCAUSEDBY"), ZeroArg: methodSet("RUN", "RUNMODAL", "BREAK", "SKIP", "QUIT", "NEWPAGE", "PREVIEW", "PAGENO")},
	"xmlport":         {Methods: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT", "SETTABLEVIEW", "SETSOURCE", "SETDESTINATION", "FILENAME", "IMPORTFILE", "EXPORTFILE", "DIRECTION", "TEXTENCODING", "OBJECTID"), ZeroArg: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT")},
	"currxmlport":     {Methods: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT", "SETTABLEVIEW", "SETSOURCE", "SETDESTINATION", "FILENAME", "IMPORTFILE", "EXPORTFILE", "DIRECTION", "TEXTENCODING", "OBJECTID"), ZeroArg: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT")},
	"port":            {Methods: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT", "SETTABLEVIEW", "SETSOURCE", "SETDESTINATION", "FILENAME", "IMPORTFILE", "EXPORTFILE", "DIRECTION", "TEXTENCODING", "OBJECTID"), ZeroArg: methodSet("RUN", "IMPORT", "EXPORT", "BREAK", "SKIP", "QUIT")},
	"query":           {Methods: methodSet("OPEN", "READ", "CLOSE", "TOPNUMBEROFROWS", "SETFILTER", "SETRANGE", "SAVEASXML", "SAVEASCSV"), ZeroArg: methodSet("OPEN", "READ", "CLOSE")},
	"dialog":          {Methods: methodSet("OPEN", "UPDATE", "CLOSE"), ZeroArg: methodSet("CLOSE")},
	"file":            {Methods: methodSet("OPEN", "CREATE", "CLOSE", "READ", "WRITE", "SEEK", "LEN", "POS", "TRUNC", "TEXTMODE", "WRITEMODE", "CREATETEMPFILE", "CREATEINSTREAM", "CREATEOUTSTREAM", "NAME", "EXISTS", "ERASE", "COPY", "RENAME", "UPLOAD", "DOWNLOAD"), ZeroArg: methodSet("CLOSE", "LEN", "POS", "TRUNC", "CREATETEMPFILE", "NAME")},
	"instream":        {Methods: methodSet("EOS", "READ", "READTEXT"), ZeroArg: methodSet("EOS")},
	"outstream":       {Methods: methodSet("WRITE", "WRITETEXT"), ZeroArg: methodSet()},
	"bigtext":         {Methods: methodSet("ADDTEXT", "GETSUBTEXT", "LENGTH", "READ", "TEXTPOS", "WRITE"), ZeroArg: methodSet("LENGTH")},
	"textbuffer":      {Methods: methodSet("ADDTEXT", "GETSUBTEXT", "LENGTH", "READ", "TEXTPOS", "WRITE"), ZeroArg: methodSet("LENGTH")},
	"recordref":       {Methods: methodSet("OPEN", "CLOSE", "GETRECORD", "SETRECORD", "FIND", "FINDFIRST", "FINDLAST", "FINDSET", "NEXT", "ISEMPTY", "COUNT", "COUNTAPPROX", "DELETE", "DELETEALL", "MODIFY", "INSERT", "INIT", "RESET", "SETRECFILTER", "SETCURRENTKEY", "SETFILTER", "SETRANGE", "GETFILTER", "FIELDNAME", "FIELDCAPTION", "TABLENUMBER", "TABLECAPTION", "RECORDID"), ZeroArg: methodSet("CLOSE", "FIND", "FINDFIRST", "FINDLAST", "FINDSET", "NEXT", "ISEMPTY", "COUNT", "COUNTAPPROX", "DELETE", "DELETEALL", "INIT", "RESET", "TABLENUMBER", "TABLECAPTION", "RECORDID")},
	"fieldref":        {Methods: methodSet("NAME", "CAPTION", "TYPE", "LENGTH", "DECIMALS", "ACTIVE", "TABLE", "NUMBER", "GETVALUE", "SETVALUE"), ZeroArg: methodSet("NAME", "CAPTION", "TYPE", "LENGTH", "DECIMALS", "ACTIVE", "TABLE", "NUMBER")},
	"keyref":          {Methods: methodSet("NAME"), ZeroArg: methodSet("NAME")},
	"testpage":        {Methods: methodSet("RUN", "RUNMODAL", "CLOSE", "EDIT", "GETRECORD", "SETRECORD", "ACTION", "VALUE", "VISUAL"), ZeroArg: methodSet("RUN", "RUNMODAL", "CLOSE")},
	"testform":        {Methods: methodSet("RUN", "RUNMODAL", "CLOSE", "EDIT", "GETRECORD", "SETRECORD", "ACTION", "VALUE", "VISUAL"), ZeroArg: methodSet("RUN", "RUNMODAL", "CLOSE")},
	"testrequestpage": {Methods: methodSet("VALUE", "ACTION"), ZeroArg: methodSet()},
}

// IsBuiltinMethodForType reports whether methodName is a built-in method of baseType
// (case-insensitive on both, prereview bugs #3 task 1).
func IsBuiltinMethodForType(baseType, methodName string) bool {
	set, ok := BuiltinMethodsByType[strings.ToLower(baseType)]
	if !ok {
		return false
	}
	return set.Methods[strings.ToUpper(methodName)]
}

// IsZeroArgMethodForType reports whether methodName is a zero-argument built-in
// method of baseType (case-insensitive on both, prereview bugs #3 task 1).
func IsZeroArgMethodForType(baseType, methodName string) bool {
	set, ok := BuiltinMethodsByType[strings.ToLower(baseType)]
	if !ok {
		return false
	}
	return set.ZeroArg[strings.ToUpper(methodName)]
}

// AllRecordMethods lists NAV 2017 Record methods (0-arg and N-arg) for CAL005 (WITH replacement).
var AllRecordMethods = map[string]bool{
	"ADDLINK":             true,
	"ASCENDING":           true,
	"CALCFIELDS":          true,
	"CALCSUMS":            true,
	"CHANGECOMPANY":       true,
	"CLEARMARKS":          true,
	"CONSISTENT":          true,
	"COPY":                true,
	"COPYFILTER":          true,
	"COPYFILTERS":         true,
	"COPYLINKS":           true,
	"COUNT":               true,
	"COUNTAPPROX":         true,
	"CURRENTKEY":          true,
	"DELETE":              true,
	"DELETEALL":           true,
	"DELETELINK":          true,
	"DELETELINKS":         true,
	"FIELDACTIVE":         true,
	"FIELDCAPTION":        true,
	"FIELDERROR":          true,
	"FIELDNAME":           true,
	"FIELDNO":             true,
	"FILTERGROUP":         true,
	"FIND":                true,
	"FINDFIRST":           true,
	"FINDLAST":            true,
	"FINDSET":             true,
	"GET":                 true,
	"GETFILTER":           true,
	"GETFILTERS":          true,
	"GETPOSITION":         true,
	"GETRANGEMAX":         true,
	"GETRANGEMIN":         true,
	"GETRECORD":           true,
	"GETVIEW":             true,
	"HASFILTER":           true,
	"HASLINKS":            true,
	"INIT":                true,
	"INSERT":              true,
	"ISEMPTY":             true,
	"ISTEMPORARY":         true,
	"LOCKTABLE":           true,
	"MARK":                true,
	"MARKEDONLY":          true,
	"MODIFY":              true,
	"MODIFYALL":           true,
	"NEXT":                true,
	"READCONSISTENCY":     true,
	"READPERMISSION":      true,
	"RECORDID":            true,
	"RENAME":              true,
	"RESET":               true,
	"SECURITYFILTERING":   true,
	"SETASCENDING":        true,
	"SETAUTOCALCFIELDS":   true,
	"SETCURRENTKEY":       true,
	"SETFILTER":           true,
	"SETPERMISSIONFILTER": true,
	"SETPOSITION":         true,
	"SETRANGE":            true,
	"SETRECFILTER":        true,
	"SETVIEW":             true,
	"TABLECAPTION":        true,
	"TABLENAME":           true,
	"TESTFIELD":           true,
	"TRANSFERFIELDS":      true,
	"VALIDATE":            true,
	"WRITEPERMISSION":     true,
}

// GlobalBuiltins are all global C/AL functions, objects, and built-in variables
// that must NOT be prefixed when eliminating WITH ... DO (CAL005).
var GlobalBuiltins = map[string]bool{
	"ABS": true, "APPLICATIONAREA": true, "APPLICATIONPATH": true, "ARRAYLEN": true, "BEEP": true,
	"BINDSUBSCRIPTION": true, "CALCDATE": true, "CANLOADTYPE": true, "CAPTIONCLASSTRANSLATE": true, "CHANGEUSERPASSWORD": true, "CLEAR": true,
	"CLEARALL": true, "CLEARLASTERROR": true, "CLIENTTYPE": true, "CLOSINGDATE": true,
	"CODECOVERAGEINCLUDE": true, "CODECOVERAGELOAD": true, "CODECOVERAGELOG": true, "CODECOVERAGEREFRESH": true,
	"CODEUNIT": true, "COMMANDLINE": true, "COMMIT": true, "COMPANYNAME": true,
	"COMPRESSARRAY": true, "CONFIRM": true, "CONTEXTURL": true, "CONVERTSTR": true,
	"COPYARRAY": true, "COPYCOMPANY": true, "COPYSTR": true, "COPYSTREAM": true, "CREATE": true,
	"CREATEDATETIME": true, "CREATEENCRYPTIONKEY": true, "CREATEGUID": true, "CURRENTCLIENTTYPE": true,
	"CURRENTDATETIME": true, "CURRENTTRANSACTIONTYPE": true, "CURRPAGE": true, "CURRREPORT": true,
	"CURRXMLPORT": true, "DATABASE": true, "DATAFILEINFORMATION": true, "DATE2DMY": true, "DATE2DWY": true,
	"DEBUGGER": true, "DECRYPT": true, "DEFAULTCLIENTTYPE": true, "DELCHR": true,
	"DELETEENCRYPTIONKEY": true, "DELSTR": true, "DIALOG": true, "DMY2DATE": true,
	"DOWNLOAD": true, "DOWNLOADFROMSTREAM": true, "DT2DATE": true, "DT2TIME": true,
	"DWY2DATE": true, "ENCRYPT": true, "ENCRYPTIONENABLED": true, "ENCRYPTIONKEYEXISTS": true,
	"ENVIRON": true, "ERASE": true, "ERROR": true, "EVALUATE": true,
	"EXISTS": true, "EXPORTDATA": true, "EXPORTENCRYPTIONKEY": true, "FILE": true, "FORMAT": true,
	"GETDEFAULTTABLECONNECTION": true, "GETDOCUMENTURL": true, "GETDOTNETTYPE": true, "GETLASTERRORCALLSTACK": true, "GETLASTERRORCODE": true,
	"GETLASTERROROBJECT": true, "GETLASTERRORTEXT": true, "GETURL": true, "GLOBALLANGUAGE": true,
	"GUIALLOWED": true, "HASTABLECONNECTION": true, "HYPERLINK": true, "IMPORTDATA": true, "IMPORTENCRYPTIONKEY": true, "IMPORTSTREAMWITHURLACCESS": true,
	"INCSTR": true, "INSSTR": true, "ISCLEAR": true, "ISNULL": true,
	"ISNULLGUID": true, "ISSERVICETIER": true, "ISSESSIONACTIVE": true, "LOWERCASE": true,
	"MAXSTRLEN": true, "MESSAGE": true, "NAVAPP": true, "NORMALDATE": true,
	"OBJECTID": true, "OBJECTTYPE": true, "OSVERSION": true, "PADSTR": true,
	"PAGE": true, "POWER": true, "PRODUCTNAME": true, "QUERY": true,
	"RANDOM": true, "RANDOMIZE": true, "REC": true, "RECORDLEVELLOCKING": true, "REGISTERTABLECONNECTION": true,
	"REPORT": true, "ROUND": true, "ROUNDDATETIME": true, "SELECTLATESTVERSION": true,
	"SELECTSTR": true, "SENDTRACETAG": true, "SERIALNUMBER": true, "SERVICEINSTANCEID": true,
	"SESSION": true, "SESSIONID": true, "SETDEFAULTTABLECONNECTION": true, "SETREPORTDEFAULTLAYOUT": true, "SETUSERPASSWORD": true,
	"SHELL": true, "SID": true, "SLEEP": true, "STARTSESSION": true, "STOPSESSION": true,
	"STRCHECKSUM": true, "STRLEN": true, "STRMENU": true, "STRPOS": true,
	"STRSUBSTNO": true, "SYNCHRONIZEALLLOGINS": true, "SYNCHRONIZESINGLELOGIN": true, "SYSTEM": true,
	"TASKSCHEDULER": true, "TEMPORARYPATH": true, "TENANTID": true, "TIME": true,
	"TODAY": true, "UNBINDSUBSCRIPTION": true, "UNREGISTERTABLECONNECTION": true, "UPLOAD": true,
	"UPLOADINTOSTREAM": true, "UPPERCASE": true, "USERID": true, "USERSECURITYID": true,
	"VARIANT2DATE": true, "VARIANT2TIME": true, "WINDOWSLANGUAGE": true, "WORKDATE": true,
	"XMLPORT": true, "XREC": true, "YIELD": true,
	// NAV 2017 system Option/enum type names: never prefixed before '::' (task 1.3).
	"ACTION": true, "DATACLASSIFICATION": true, "DATAERROR": true, "DATATYPE": true,
	"DATEORDER": true, "DEFAULTLAYOUT": true, "EXECUTIONCONTEXT": true, "EXECUTIONMODE": true,
	"FIELDCLASS": true, "FIELDTYPE": true, "FORM": true, "NOTIFICATIONSCOPE": true,
	"REPORTFORMAT": true, "SECURITYFILTER": true, "TABLECONNECTIONTYPE": true, "TESTPERMISSIONS": true,
	"TEXTENCODING": true, "TEXTFORMAT": true, "TRANSACTIONMODEL": true, "TRANSACTIONTYPE": true,
	"VERBOSITY": true,
}

// SystemTriggerNames lists platform/system procedure/trigger names whose parameters must not be renamed by CAL011.
var SystemTriggerNames = map[string]bool{
	"ONRUN":                 true,
	"ONINSERT":              true,
	"ONMODIFY":              true,
	"ONDELETE":              true,
	"ONRENAME":              true,
	"ONVALIDATE":            true,
	"ONLOOKUP":              true,
	"ONASSISTEDIT":          true,
	"ONDRILLDOWN":           true,
	"ONACTION":              true,
	"ONINIT":                true,
	"ONOPENPAGE":            true,
	"ONCLOSEPAGE":           true,
	"ONFINDRECORD":          true,
	"ONNEXTRECORD":          true,
	"ONAFTERGETRECORD":      true,
	"ONAFTERGETCURRRECORD":  true,
	"ONNEWRECORD":           true,
	"ONINSERTRECORD":        true,
	"ONMODIFYRECORD":        true,
	"ONDELETERECORD":        true,
	"ONQUERYCLOSEPAGE":      true,
	"ONINITREPORT":          true,
	"ONPREREPORT":           true,
	"ONPOSTREPORT":          true,
	"ONPREDATAITEM":         true,
	"ONPOSTDATAITEM":        true,
	"ONINITXMLPORT":         true,
	"ONPREXMLPORT":          true,
	"ONPOSTXMLPORT":         true,
	"ONAFTERINITRECORD":     true,
	"ONBEFOREINSERTRECORD":  true,
	"ONAFTERINSERTRECORD":   true,
	"ONBEFOREMODIFYRECORD":  true,
	"ONAFTERMODIFYRECORD":   true,
	"ONBEFOREPASSFIELD":     true,
	"ONAFTERASSIGNFIELD":    true,
	"ONBEFOREPASSVARIABLE":  true,
	"ONAFTERASSIGNVARIABLE": true,
	"ONCONTROLADDIN":        true,
	"ONINPUTCHANGE":         true,
}

func IsStatementKeyword(s string) bool {
	return StatementKeywords[strings.ToUpper(s)]
}

func IsDeclKeyword(s string) bool {
	return DeclKeywords[strings.ToUpper(s)]
}

func IsZeroArgGlobalBuiltin(s string) bool {
	return ZeroArgGlobalBuiltins[strings.ToUpper(s)]
}

func IsRecordZeroArgMethod(s string) bool {
	return RecordZeroArgMethods[strings.ToUpper(s)]
}

func IsObjectZeroArgMethod(s string) bool {
	return ObjectZeroArgMethods[strings.ToUpper(s)]
}

func IsRecordMethod(s string) bool {
	return AllRecordMethods[strings.ToUpper(s)]
}

func IsGlobalBuiltin(s string) bool {
	return GlobalBuiltins[strings.ToUpper(s)]
}

func IsSystemTriggerName(s string) bool {
	return SystemTriggerNames[strings.ToUpper(s)]
}
