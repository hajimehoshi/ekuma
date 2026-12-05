# Engine comparison results

The results of the [engine comparison](README.md) for each benchmark. The summary in
[Results](README.md#results) gives the date and the machine of the measurement, and
[Method](README.md#method) explains how the times are measured and compared. The raw
outputs are [v8.txt](results/darwin_arm64/v8.txt) and
[micro.txt](results/darwin_arm64/micro.txt).

## V8 benchmark suite v7

Time relative to Ekuma's:

<!-- BEGIN jsbench V8.relative -->

```
                                                           go-quickjs     go-quickjs  modernc.org/                  QuickJS  v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      (interpreter)  (JIT)
Richards      1.00    8.58   8.03  1.41   7.70      48.1   1.22           0.232        7.17         1.30      6.83   2.01    1.44           0.0544
DeltaBlue     1.00   10.3    7.79  1.57   7.18      61.6   1.22           0.211        7.74         1.58      6.82   2.12    1.64           0.0186
Encrypt       1.00   12.6   12.4   1.47   5.50      52.1   0.868          0.193        6.80         1.10       n/a   1.85    1.66           0.0475
Decrypt       1.00   15.1   14.2   1.67   7.00      61.9   0.984          0.218        8.37         1.49       n/a   2.11    1.83           0.0392
RayTrace      1.00   14.0   18.3   1.70   9.84      52.8   1.01           0.382        8.54         1.42     10.5    2.43    1.17           0.0450
Earley        1.00    7.67   8.09  1.19   5.19      43.6   1.23           0.689        6.69         1.37       n/a   1.90    0.721          0.0456
Boyer         1.00   10.2    9.91  1.22   7.61      70.8   0.940          0.498        7.79         0.959      n/a   1.75    0.981          0.0670
RegExp        1.00   17.4   17.7   1.82   9.74        n/a  1.11           0.873       18.1          1.94     48.2   13.5     0.968          0.338
Splay         1.00    7.49   6.78  1.14   4.76      33.1   1.03           0.762        4.41         0.911     5.30   1.47    0.828          0.147
NavierStokes  1.00   19.1   19.4   1.41   7.12      87.8   0.997          0.245        6.28         1.26     12.6    2.39    2.69           0.151
Geomean       1.00   11.6   11.4   1.44   6.98      54.9   1.05           0.367        7.67         1.30     10.8    2.40    1.29           0.0674
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                    QuickJS  v8go           v8go
Benchmark     Unit  Ekuma   goja    Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      (interpreter)  (JIT)
Richards      ms      1.19    10.2     9.53    1.67     9.13      57.0     1.45           0.275        8.51         1.54      8.11     2.39    1.71           0.0646
DeltaBlue     ms      1.95    20.2    15.2     3.06    14.0      120       2.39           0.412       15.1          3.09     13.3      4.14    3.20           0.0363
Encrypt       ms      2.02    25.4    25.1     2.96    11.1      105       1.75           0.389       13.7          2.21       n/a     3.72    3.34           0.0958
Decrypt       ms     33.2    502     471      55.4    232       2053      32.6            7.23       278           49.5        n/a    70.0    60.7            1.30
RayTrace      ms      9.62   134     176      16.4     94.7      508       9.76           3.68        82.2         13.7     101       23.4    11.3            0.433
Earley        ms      2.15    16.5    17.4     2.57    11.2       93.9     2.65           1.48        14.4          2.96       n/a     4.10    1.55           0.0981
Boyer         ms     31.4    320     311      38.3    239       2223      29.5           15.7        245           30.1        n/a    55.0    30.8            2.10
RegExp        ms     12.9    224     228      23.5    125           n/a   14.2           11.2        234           25.0     620      174      12.5            4.36
Splay         µs    774     5797    5243     886     3681      25597     797            589         3413          705      4098     1134     641            114
NavierStokes  ms     19.7    377     382      27.9    140       1729      19.6            4.83       124           24.9     249       47.0    53.0            2.98
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS  v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      (interpreter)  (JIT)
empty_loop              1.00     17.6     18.2    1.95      9.34   n/a   0.504          0.603        6.12         1.06       9.13   1.79    2.50           0.247
empty_down_loop         1.00     16.1     16.6    1.85     10.0    n/a   0.433          0.573        5.74         0.945      8.43   1.71    2.13           0.226
empty_down_loop2        1.00     19.2     18.8    1.71      9.45   n/a   1.73           0.546        7.51         1.50      13.4    2.20    2.48           0.218
empty_do_loop           1.00     18.3     18.8    2.07     10.9    n/a   0.434          0.572        6.66         0.947      8.35   2.24    2.16           0.224
date_now                1.00      3.33     3.27   0.981     2.20   n/a   1.06           0.949        2.50         1.07       4.00   0.634   0.833          0.670
date_parse              1.00      2.49     2.50   1.60       n/a   n/a   2.12           2.10         7.91         1.12       6.27   2.16    3.11           2.84
prop_read               1.00     16.2     16.6    1.58     11.3    n/a   0.859          0.266        7.34         1.02      10.6    2.31    1.91           0.0972
prop_write              1.00     18.6     18.9    1.26     13.2    n/a   0.799          0.255        7.85         1.17      12.2    2.26    2.26           0.123
prop_update             1.00     20.3     20.4    3.36     13.6    n/a   0.569          0.117        7.48         1.40      15.0    1.95    2.85           0.114
prop_create             1.00     10.2     10.3    2.23     12.5    n/a   1.92           1.35         6.65         1.49      11.0    2.25    0.914          0.353
prop_clone              1.00     24.4     29.5    1.28     10.5    n/a   0.687          0.766       17.6          2.49      14.8    4.89    0.168          0.130
prop_delete             1.00     12.4     11.7    2.42     16.0    n/a   1.37           1.98         9.36         1.86       7.91   2.45    1.08           0.958
array_read              1.00     14.4     14.9    1.94      8.42   n/a   0.817          0.271        6.17         0.936     10.4    2.23    2.85           0.187
array_write             1.00     11.6     11.6    1.24     10.9    n/a   0.713          0.370        6.97         1.15      32.0    1.64    3.18           0.0856
array_update            1.00     16.6     19.0    2.71     10.5    n/a   0.513          0.404        6.92         1.78      19.3    2.05    4.31           0.104
array_prop_create       1.00     17.5     18.4    3.39      7.63   n/a   1.21           0.905        3.96         1.26      13.6    1.74    2.02           0.283
array_slice             1.00     54.2     53.8    3.89     18.2    n/a   3.64           3.65        82.1          1.77      38.9   15.0     0.172          0.138
array_length_read       1.00     16.7     17.1    1.71      9.56   n/a   0.959          0.271        7.58         1.11      10.5    2.43    1.94           0.270
array_length_decr       1.00     16.4     16.6    8.39      8.51   n/a   1.04           0.863       16.1          2.05      11.9    2.95    3.73           2.55
array_hole_length_decr  1.00      8.49     8.35   3.64      6.23   n/a   0.479          0.366        9.49         2.76       8.85   2.82    1.59           1.10
array_push              1.00     10.5     10.6    1.43      7.71   n/a   0.734          0.328        5.64         0.769      6.98   1.23    0.836          0.103
array_pop               1.00     13.0     12.2    4.62     13.1    n/a   1.52           0.472       20.9          2.42      11.4    3.22    1.39           0.191
typed_array_read        1.00      7.43     7.77   1.42      5.07   n/a   0.707          0.137        6.10         1.15       5.28   1.16    1.59           0.107
typed_array_write       1.00     17.3     17.7    3.93     19.4    n/a   1.12           0.388        9.13         2.13      26.3    2.39    2.98           0.0585
arguments_read          1.00     23.7     24.5    1.35     12.7    n/a   1.07           0.113        9.57         0.820       n/a   1.80    1.31           0.166
arguments_strict_read   1.00     23.0     22.9    1.35     12.8    n/a   1.08           0.109        7.16         0.816       n/a   1.48    1.31           0.166
global_read             1.00     15.3     16.4    1.65      7.49   n/a   0.894          0.279        5.38         0.852     10.2    3.07    1.57           0.0642
global_write            1.00     39.1     37.6    2.22     18.5    n/a   0.966          0.954       10.4          0.955     19.4    2.00    2.15           0.119
global_write_strict     1.00     43.1     47.6    2.36     18.4    n/a   0.999          0.881       10.3          0.969     21.0    2.18    2.30           0.119
local_destruct          1.00     10.8     10.2    1.85     26.4    n/a   1.39           1.05        14.6          1.62      48.3    2.33    2.26           0.0860
global_destruct         1.00     12.0     12.1    1.13     21.7    n/a   1.06           1.00        11.1          1.22      13.5    1.77    2.02           0.132
global_destruct_strict  1.00     14.4     13.1    1.10     24.8    n/a   1.04           1.00        11.1          1.20      13.6    1.84    1.96           0.132
global_func_call        1.00      9.42     9.61   2.12      7.47   n/a   0.558          0.0961       9.36         0.912      7.23   1.87    2.09           0.0146
func_call               1.00     11.2     10.8    2.97     10.7    n/a   0.656          0.984       12.3          1.18       7.83   2.53    2.95           0.0208
func_closure_call       1.00     15.3     11.6    3.05     11.5    n/a   3.57           1.31        11.8          1.18      11.8    2.65    2.60           0.392
int_arith               1.00     19.3     18.4    1.83      8.11   n/a   0.856          0.335        6.90         1.05      14.9    6.45    4.50           0.330
float_arith             1.00     19.5     19.6    1.34      6.11   n/a   0.682          0.198        4.78         0.926      8.42   1.73    2.40           0.0998
map_set_string          1.00      3.88     3.89   1.26      6.17   n/a   1.19           1.08         5.99         1.30       4.40   1.23    0.533          0.197
map_set_int             1.00      4.67     4.93   1.26      7.22   n/a   1.36           1.07         4.17         0.950     71.2    1.10    0.781          0.269
map_set_bigint          1.00      4.09     4.17   1.44       n/a   n/a   1.11           0.744        4.75         0.872     90.6    0.831   1.08           0.708
map_delete              1.00      3.36     3.18   0.768     4.73   n/a   1.01           0.846        3.88         1.33        n/a   0.953   0.411          0.183
weak_map_set            1.00   2191     2677     33.5       2.96   n/a   1.03           1.51         3.45         0.915       n/a   0.728   0.676          0.301
weak_map_delete         1.00     39.9     35.9    1.05      4.22   n/a   1.51           1.44         3.58         0.681       n/a   0.827   0.633          0.284
array_for               1.00     13.4     40.4    1.64      8.03   n/a   0.811          0.285        5.98         0.863      8.78   2.06    2.31           0.189
array_for_in            1.00     16.8     16.8    2.39      7.10   n/a   0.572          0.498       12.2          1.93       8.41   2.38    1.00           0.814
array_for_of            1.00      7.88     7.83   1.07      6.72   n/a   0.503          0.352       12.7          1.09       6.18   1.76    2.97           0.357
math_min                1.00      8.16     9.30   1.73      5.45   n/a   0.974          0.105        5.96         1.18       6.17   1.16    1.26           0.0198
regexp_ascii            1.00      9.01     8.98   1.72      4.36   n/a   1.09           1.07         3.65         1.38      10.1    1.10    0.457          0.299
regexp_utf16            1.00     10.1      8.53   1.94      3.76   n/a   1.23           1.15         3.48         1.47      10.1    1.51    0.453          0.282
regexp_replace          1.00      7.54    16.1    2.55      3.86   n/a   1.39           1.06         5.35         1.99      57.9    7.72    0.659          0.496
string_length           1.00     27.1     27.8    1.50      8.81   n/a   0.764          0.247       10.6          0.813      8.93   2.23    2.25           0.164
string_build1           1.00     10.9      9.93   3.65     16.7    n/a   1.82           1.81         4.68         1.48      15.3    1.61    1.53           0.291
string_build1x          1.00     10.7     13.0    4.12     24.6    n/a   3.83           1.79         5.16         1.57      14.7    1.66    1.42           0.301
string_build2c          1.00     10.1     10.2    3.54     25.9    n/a   1.67           1.93         5.32         1.41      17.3    1.86    1.36           0.285
string_build2           1.00      5.24     5.88   1.84      8.34   n/a   1.65           0.829        5.43         1.02      11.0    3.58    0.732          0.693
string_build3           1.00     12.1      8.99   1.56      8.38   n/a   1.75           1.39         5.48         1.55       6.58   1.50    0.677          0.468
string_build4           1.00      2.97     3.19   1.28      5.91   n/a   1.07           0.495        3.86         1.33       4.64   1.47    0.412          0.0835
string_build_large1     1.00      8.90     8.71   2.91    711      n/a   1.47           1.80        12.4          1.06     138      4.39    1.14           0.781
string_build_large2     1.00      9.15     9.51   3.29   1552      n/a   3.03           2.48        11.8          3.47     135      3.50    1.20           0.683
string_concat           1.00      7.34     7.31   7.18      8.09   n/a   7.44           7.46         9.43         2.35      15.3    2.68    0.863          0.746
string_array_join       1.00      6.33     6.30   2.21      2.93   n/a   3.61           3.45         8.13         1.32       7.62   2.46    1.52           0.919
string_template         1.00      6.18     6.07  10.9      12.9    n/a   3.34           4.76        12.8          2.58      28.6    3.70    2.56           1.96
int_to_string           1.00      5.93     5.82   2.11      5.48   n/a   2.00           1.55         7.06         1.73       7.23   2.07    0.996          0.271
int_toString            1.00      7.47     7.43   2.11      5.75   n/a   1.64           1.28        10.2          1.62       7.93   1.78    1.01           0.356
float_to_string         1.00      2.29     2.26   1.18      1.15   n/a   0.883          0.785        4.07         0.711      4.28   1.94    0.627          0.404
float_toString          1.00      3.36     3.28   1.79      2.19   n/a   1.14           0.960        7.55         1.02       7.22   2.89    0.971          0.682
float_toFixed           1.00      7.82     7.92   2.16      2.24   n/a   1.07           0.857        3.57         0.983      3.62   0.985   1.19           0.914
float_toPrecision       1.00      3.04     3.07   7.93      2.81   n/a   1.06           0.857        4.01         1.19       3.86   1.17    0.898          0.644
float_toExponential     1.00      2.93     2.92   8.11      2.93   n/a   1.16           0.936        4.01         1.24       3.86   1.16    0.903          0.636
string_to_int           1.00     12.1     15.4    5.35      5.90   n/a   1.61           0.148       16.1          5.07      17.0    6.12    1.51           0.374
string_to_float         1.00     10.5     13.3    4.21      5.91   n/a   2.49           0.307       16.1          8.19      15.3    5.94    2.61           1.74
bigint32_arith          1.00     23.1     23.0   14.1      21.5    n/a   0.904          0.172       10.5          4.01      12.4    2.25    2.46           0.338
bigint64_arith          1.00      7.83     7.72   4.47      7.16   n/a   0.317          0.0657       4.63         1.80       6.80   1.05    0.930          0.843
bigint256_arith         1.00      3.74     3.72   2.27      3.56   n/a   1.43           1.08         3.92         1.84       5.42   1.10    0.671          0.414
Geomean                 1.00     11.4     11.8    2.34      9.18   n/a   1.14           0.655        7.34         1.36      12.0    2.03    1.35           0.268
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS   v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       (interpreter)  (JIT)
empty_loop              ns      2.31      40.6       42.0      4.50      21.6   n/a      1.16           1.39        14.1          2.44     21.1       4.12     5.77          0.570
empty_down_loop         ns      2.47      39.8       41.1      4.57      24.8   n/a      1.07           1.42        14.2          2.33     20.8       4.23     5.26          0.559
empty_down_loop2        ns      2.58      49.5       48.4      4.41      24.4   n/a      4.47           1.41        19.4          3.88     34.6       5.68     6.39          0.564
empty_do_loop           ns      2.46      44.9       46.1      5.09      26.8   n/a      1.07           1.41        16.4          2.33     20.5       5.50     5.30          0.550
date_now                ns     37.0      123        121       36.3       81.5   n/a     39.3           35.1         92.4         39.7     148        23.5     30.8          24.8
date_parse              µs      1.38       3.43       3.45     2.21        n/a  n/a      2.92           2.90        10.9          1.55      8.65      2.98     4.29          3.91
prop_read               ns     11.8      190        195       18.6      132     n/a     10.1            3.12        86.3         11.9     125        27.2     22.4           1.14
prop_write              ns      7.69     143        146        9.71     101     n/a      6.15           1.96        60.4          8.96     94.1      17.4     17.4           0.943
prop_update             ns     14.0      284        287       47.2      191     n/a      7.97           1.64       105           19.6     210        27.3     40.0           1.60
prop_create             ns    257       2627       2641      574       3219     n/a    493            348         1709          383      2818       578      235            90.6
prop_clone              ns    161       3934       4755      207       1693     n/a    111            124         2832          401      2385       788       27.1          21.0
prop_delete             ns    474       5869       5544     1146       7593     n/a    651            939         4441          881      3755      1162      511           455
array_read              ns     28.1      405        417       54.4      237     n/a     23.0            7.62       173           26.3     291        62.6     80.1           5.26
array_write             ns     19.7      229        228       24.6      216     n/a     14.1            7.31       138           22.6     631        32.5     62.8           1.69
array_update            ns     30.8      510        586       83.5      324     n/a     15.8           12.4        213           54.8     594        63.1    133             3.20
array_prop_create       µs      6.83     120        125       23.1       52.1   n/a      8.26           6.18        27.0          8.57     92.9      11.9     13.8           1.93
array_slice             ns    697      37764      37494     2712      12650     n/a   2538           2544        57201         1234     27104     10471      120            96.0
array_length_read       ns     11.0      183        188       18.7      105     n/a     10.5            2.98        83.3         12.2     116        26.7     21.3           2.96
array_length_decr       µs      7.14     117        118       59.9       60.7   n/a      7.45           6.16       115           14.7      85.1      21.1     26.6          18.2
array_hole_length_decr  µs     16.3      139        136       59.3      102     n/a      7.82           5.98       155           45.1     144        46.0     25.9          17.9
array_push              µs      9.17      96.7       97.1     13.1       70.7   n/a      6.73           3.01        51.8          7.05     64.0      11.3      7.67          0.946
array_pop               µs      6.40      83.0       78.0     29.6       84.1   n/a      9.75           3.02       134           15.5      73.0      20.6      8.93          1.22
typed_array_read        ns     55.1      409        428       78.4      279     n/a     38.9            7.55       336           63.4     291        64.0     87.7           5.89
typed_array_write       ns     23.6      408        417       92.8      459     n/a     26.4            9.16       215           50.1     621        56.3     70.2           1.38
arguments_read          ns    156       3715       3835      211       1986     n/a    168             17.6       1498          128          n/a    281      205            26.0
arguments_strict_read   ns    159       3661       3644      215       2041     n/a    172             17.3       1139          130          n/a    235      209            26.4
global_read             ns     10.8      166        177       17.9       81.1   n/a      9.68           3.03        58.3          9.22    111        33.3     17.0           0.696
global_write            ns      7.39     288        278       16.4      136     n/a      7.14           7.05        77.0          7.05    143        14.7     15.9           0.881
global_write_strict     ns      6.83     295        325       16.1      126     n/a      6.82           6.01        70.2          6.62    144        14.9     15.7           0.812
local_destruct          ns     82.1      886        842      152       2170     n/a    114             86.5       1197          133      3968       192      186             7.06
global_destruct         ns     97.3     1167       1177      110       2111     n/a    103             97.6       1080          119      1316       173      196            12.8
global_destruct_strict  ns     98.1     1413       1287      108       2434     n/a    102             98.3       1084          118      1336       181      192            12.9
global_func_call        ns     31.6      297        303       66.7      236     n/a     17.6            3.03       295           28.8     228        58.9     66.1           0.462
func_call               ns     23.1      257        248       68.4      247     n/a     15.1           22.7        284           27.3     181        58.3     68.0           0.479
func_closure_call       ns     25.6      391        296       78.1      295     n/a     91.6           33.7        302           30.2     304        67.9     66.8          10.1
int_arith               µs      4.51      87.0       83.1      8.25      36.6   n/a      3.86           1.51        31.1          4.75     67.1      29.1     20.3           1.49
float_arith             µs      7.33     143        143        9.82      44.8   n/a      5.00           1.45        35.0          6.78     61.7      12.6     17.6           0.731
map_set_string          µs    108        418        419      136        665     n/a    128            116          645          140       474       132       57.4          21.3
map_set_int             µs     71.8      335        354       90.6      518     n/a     98.0           76.9        300           68.3    5116        79.3     56.1          19.3
map_set_bigint          µs    101        414        423      146           n/a  n/a    112             75.4        481           88.3    9174        84.1    109            71.7
map_delete              µs    143        481        456      110        677     n/a    145            121          556          191          n/a    137       58.9          26.3
weak_map_set            µs     62.4   136632     166899     2086        185     n/a     64.3           94.2        215           57.0        n/a     45.4     42.1          18.8
weak_map_delete         µs    132       5247       4729      138        555     n/a    199            190          471           89.6        n/a    109       83.3          37.3
array_for               ns    534       7155      21568      878       4288     n/a    433            152         3193          461      4686      1100     1235           101
array_for_in            µs      1.44      24.3       24.3      3.45      10.3   n/a      0.826          0.719       17.6          2.79     12.1       3.44     1.45          1.18
array_for_of            ns    777       6122       6086      829       5219     n/a    391            273         9838          847      4800      1366     2311           278
math_min                µs     13.9      113        129       24.0       75.5   n/a     13.5            1.46        82.6         16.4      85.4      16.1     17.4           0.274
regexp_ascii            µs    101        908        904      173        440     n/a    110            108          368          139      1020       111       46.1          30.1
regexp_utf16            µs    111       1114        943      214        415     n/a    136            127          385          163      1122       167       50.1          31.2
regexp_replace          µs    127        960       2050      324        491     n/a    177            135          681          253      7367       983       83.9          63.2
string_length           ns     12.3      334        342       18.5      109     n/a      9.42           3.05       131           10.0     110        27.5     27.8           2.02
string_build1           µs      7.74      84.4       76.8     28.2      129     n/a     14.1           14.0         36.2         11.5     118        12.5     11.9           2.25
string_build1x          µs      7.44      79.8       97.0     30.6      183     n/a     28.5           13.3         38.4         11.7     110        12.4     10.6           2.23
string_build2c          µs      8.18      82.9       83.3     29.0      212     n/a     13.7           15.8         43.5         11.6     142        15.2     11.1           2.33
string_build2           µs     17.6       92.5      104       32.5      147     n/a     29.0           14.6         95.8         18.0     194        63.1     12.9          12.2
string_build3           µs     18.1      219        162       28.2      151     n/a     31.6           25.1         98.9         28.0     119        27.1     12.2           8.46
string_build4           µs     27.8       82.4       88.5     35.6      164     n/a     29.8           13.7        107           37.0     129        40.7     11.4           2.32
string_build_large1     µs    192       1714       1677      560     136862     n/a    283            346         2384          204     26467       845      219           150
string_build_large2     µs    207       1899       1974      682     321949     n/a    629            514         2447          719     28105       725      250           142
string_concat           ns    230       1688       1681     1651       1859     n/a   1711           1716         2167          540      3507       616      198           172
string_array_join       ns    246       1557       1550      544        721     n/a    887            849         1998          324      1873       606      374           226
string_template         ns    118        729        716     1291       1523     n/a    395            563         1507          305      3383       437      303           231
int_to_string           ns     39.0      231        227       82.4      214     n/a     78.2           60.6        276           67.5     282        80.9     38.9          10.6
int_toString            ns     47.8      357        356      101        275     n/a     78.5           61.2        489           77.4     380        85.3     48.2          17.0
float_to_string         ns    212        485        480      251        245     n/a    188            167          864          151       909       412      133            85.8
float_toString          ns    146        490        479      261        319     n/a    166            140         1102          148      1054       422      142            99.6
float_toFixed           ns    201       1569       1588      432        450     n/a    214            172          715          197       726       198      239           183
float_toPrecision       ns    195        592        597     1543        548     n/a    206            167          780          232       750       227      175           125
float_toExponential     ns    195        570        568     1579        570     n/a    225            182          782          242       752       225      176           124
string_to_int           ns      9.43     114        145       50.4       55.6   n/a     15.2            1.39       152           47.8     160        57.7     14.3           3.52
string_to_float         ns     12.0      126        159       50.5       70.9   n/a     29.8            3.69       193           98.2     183        71.2     31.2          20.8
bigint32_arith          µs      8.19     189        188      115        176     n/a      7.40           1.41        86.3         32.8     101        18.4     20.1           2.77
bigint64_arith          µs     24.6      193        190      110        176     n/a      7.80           1.62       114           44.2     167        25.9     22.9          20.8
bigint256_arith         µs     54.2      203        202      123        193     n/a     77.6           58.6        212           99.6     294        59.4     36.4          22.4
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- QJS in V8 benchmark suite v7 (Encrypt, Decrypt): `ReferenceError: setupEngine is not defined`
- QJS in V8 benchmark suite v7 (Earley, Boyer): `SyntaxError: Octal escape sequences are not allowed in strict mode`
- Paserati in QuickJS microbench (date_parse): `Runtime Error at date_parse (microbench.js:216:42): Uncaught exception: TypeError: d1.toGMTString is not a function`
- Paserati in QuickJS microbench (map_set_bigint): `Runtime Error at map_set_bigint (microbench.js:837:42): Uncaught exception: Error: bug in Map`
- otto in QuickJS microbench (all 74): `microbench.js: Line 91:18 Unexpected token ) (and 917 more errors)`
- QJS in QuickJS microbench (arguments_read, arguments_strict_read): `ReferenceError: sum is not defined`
- QJS in QuickJS microbench (map_delete, weak_map_set, weak_map_delete): `ReferenceError: len is not defined`

<!-- END jsbench missing -->

## Environment

<!-- BEGIN jsbench environment -->

|  | V8 benchmark suite v7 | QuickJS microbench |
| --- | --- | --- |
| date | 2026-12-05T23:11:37+09:00 | 2026-12-05T23:15:28+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.4.0-alpha.0.20261205140109-2a008a56b2c6 | v0.4.0-alpha.0.20261205140109-2a008a56b2c6 |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.35.0 | v0.35.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 5.17 4.69 5.39 | 7.17 6.19 5.89 |
| load-end | 7.17 6.19 5.89 | 6.06 6.12 5.94 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
