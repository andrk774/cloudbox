package media

import (
 "bytes"
 "context"
 "fmt"
 "net/http"
 "net/http/httptest"
 "sync/atomic"
 "testing"
)

func TestVideoThumbnailCannotFetchPlaylistURL(t *testing.T){
 if !HasFFmpeg(){t.Skip("real FFmpeg required")}
 var requests atomic.Int32
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){requests.Add(1);http.Error(w,"controlled fixture",404)}));defer srv.Close()
 data:=[]byte(fmt.Sprintf("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:2,\n%s/segment.ts\n#EXT-X-ENDLIST\n",srv.URL))
 _,_ = Thumbnail(context.Background(),bytes.NewReader(data),int64(len(data)),"video/mp4",128,t.TempDir())
 if requests.Load()!=0{t.Fatalf("uploaded playlist caused %d network requests",requests.Load())}
}
