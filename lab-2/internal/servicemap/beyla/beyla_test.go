package beyla

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAddressesAreNotServices(t *testing.T) {
	row := func(namespace, server string) string {
		return fmt.Sprintf(`{"metric":{"client_k8s_namespace_name":"shop","client":"web","server_k8s_namespace_name":%q,"server":%q},"value":[1,"2"]}`, namespace, server)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s,%s]}}`, row("shop", "cart"), row("", "10.0.0.1"))
	}))
	defer srv.Close()
	source, err := Source(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	got, err := source(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("got %v, want only the connection to cart", got)
	}
}
