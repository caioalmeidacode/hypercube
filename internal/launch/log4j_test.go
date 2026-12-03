package launch

import (
	"strings"
	"testing"
)

func TestLog4j(t *testing.T) {
	var out []string
	p := &log4jParser{emit: func(s string) { out = append(out, s) }}
	for _, l := range []string{
		`<log4j:Event logger="cpw.mods.modlauncher.Launcher" timestamp="1795466762697" level="INFO" thread="main">`,
		`  <log4j:Message><![CDATA[ModLauncher running]]></log4j:Message>`,
		`</log4j:Event>`,
		`Exception in thread "main" boom`,
		`<log4j:Event logger="x.Y" timestamp="1" level="ERROR" thread="Render thread">`,
		`  <log4j:Message><![CDATA[line one`, `line two]]></log4j:Message>`,
		`  <log4j:Throwable><![CDATA[java.lang.Err: x`, `	at a.b(C.java:1)`, `]]></log4j:Throwable>`,
		`</log4j:Event>`,
	} {
		p.Line(l)
	}
	if len(out) != 6 || !strings.HasSuffix(out[0], "[main/INFO] [Launcher]: ModLauncher running") || out[1] != `Exception in thread "main" boom` || !strings.Contains(out[2], "[Render thread/ERROR] [Y]: line one") || out[4] != "java.lang.Err: x" {
		t.Fatalf("%q", out)
	}
}
