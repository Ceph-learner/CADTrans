;; ================================================================
;;  cadtr.lsp  ——  CADTrans 的 AutoCAD 侧核心（只用核心 AutoLISP，accoreconsole 可跑）
;;
;;  (cadtr:extract "out.txt")          导出全部文字实体：类型|handle|所在块/布局|图层|原文
;;  (cadtr:replace "repl.txt" "log")   按 handle 回写译文，可另写校对日志及句柄映射
;;  (cadtr:enfonts)                    中译英时把宋体/仿宋/天正等英文难看的样式换成 gbenor.shx
;;  (cadtr:fixfonts)                   英译中时给缺大字体的 SHX 样式补 gbcbig.shx
;;
;;  兼容性：
;;    * AutoCAD 2021+（LISPSYS>0）：导出文件用 UTF-8 写，回写时 (chr 码位) 生成真 Unicode 字符
;;    * 更老版本：导出走 ANSI 代码页；回写用 \U+XXXX 转义（AutoCAD 所有版本都能正确显示）
;;    * repl.txt 由程序生成，纯 ASCII：非 ASCII 字符写成 <chr 2>XXXX; ，与系统代码页无关
;;    * 字段分隔符 chr 1
;; ================================================================

(setq cadtr:sep (chr 1))

(defun cadtr:uni-p ()
  (and (>= (atof (getvar "ACADVER")) 24.1)
       (getvar "LISPSYS") (> (getvar "LISPSYS") 0)))

;; 先试 UTF-8，失败（老版本参数过多 / LISPSYS=0）退回 ANSI
(defun cadtr:openw (path / r)
  (setq r (vl-catch-all-apply 'open (list path "w" "utf8")))
  (if (or (vl-catch-all-error-p r) (null r))
    (progn (setq cadtr:enc "ansi") (open path "w"))
    (progn (setq cadtr:enc "utf8") r)))

(defun cadtr:cnt (k / p)
  (if (setq p (assoc k cadtr:stat))
    (setq cadtr:stat (subst (cons k (1+ (cdr p))) p cadtr:stat))
    (setq cadtr:stat (cons (cons k 1) cadtr:stat))))

;; MTEXT 全文 = 所有组码 3 依次拼接 + 最后的组码 1
(defun cadtr:mtext (ed / s p)
  (setq s "")
  (foreach p ed (if (= (car p) 3) (setq s (strcat s (cdr p)))))
  (strcat s (cond ((cdr (assoc 1 ed))) (""))))

;; 提取单个实体的纯文本内容（标注、引线和属性分别按语义选用不同的组码）
(defun cadtr:get-text (ed typ / txt)
  (setq txt nil)
  (cond
    ((= typ "MTEXT") (setq txt (cadtr:mtext ed)))
    ((= typ "TEXT") (setq txt (cdr (assoc 1 ed))))
    ((and (= typ "ATTRIB") (not (cadtr:hidden-attr ed))) (setq txt (cdr (assoc 1 ed))))
    ;; ATTDEF：图纸上实际显示的是「标记」(组码2)；「默认」(组码1) 与「提示」(组码3)
    ;; 只是属性定义模板，不参与翻译，避免把"一期扩建厂房""图名为一行时"译错。
    ((= typ "ATTDEF") (setq txt (cdr (assoc 2 ed))))
    ((= typ "DIMENSION")
     (setq txt (cdr (assoc 1 ed)))
     (if (member txt '("" "<>")) (setq txt nil)))
    ((member typ '("MULTILEADER" "MLEADER"))
     (if (and (= 1 (cdr (assoc 290 ed))) (/= "LEADER_LINE{" (cdr (assoc 304 ed))))
       (setq txt (cdr (assoc 304 ed))))))
  txt)

;; 属性标志第 1 位表示不可见。隐藏属性常存储设备键值，保留其原始数据。
(defun cadtr:hidden-attr (ed)
  (/= 0 (logand 1 (cadtr:val 70 ed 0))))

(defun cadtr:display-block (name)
  (and name (wcmatch (strcase name) "`*D#*,`*T#*")))

(defun cadtr:emit (f e owner / ed typ lay txt a)
  (setq ed (entget e))
  (if ed
    (progn
      (setq typ (cdr (assoc 0 ed))
            lay (cond ((cdr (assoc 8 ed))) ("")))
      ;; 跳过隐藏备份图层 CADTR_ORIGINAL，避免备份原文干扰复检与提取
      (if (and (/= (strcase lay) "CADTR_ORIGINAL")
               (not (and (wcmatch (strcase lay) "CADTR_REVIEW_*") (cadtr:marker-p e))))
        (progn
          (if (and (= typ "ATTRIB") (cadtr:hidden-attr ed)) (cadtr:cnt "HIDDEN_ATTRIB"))
          ;; 块定义内的 ATTDEF 只是模板（无 410 布局组码），不显示也不该翻译
          (setq txt (if (and (= typ "ATTDEF") (null (assoc 410 ed)))
                      nil
                      (cadtr:get-text ed typ)))
          (if (= typ "ACAD_TABLE")
            (progn
              (cadtr:cnt typ)
              (write-line (strcat "#TABLE" cadtr:sep (cdr (assoc 5 ed)) cadtr:sep owner cadtr:sep
                            lay cadtr:sep (cadtr:val 2 ed "") cadtr:sep (itoa (cadtr:val 91 ed 0))
                            cadtr:sep (itoa (cadtr:val 92 ed 0))) f)))
          (if (and txt (/= txt ""))
            (write-line (strcat typ cadtr:sep (cdr (assoc 5 ed)) cadtr:sep owner cadtr:sep
                                lay cadtr:sep txt) f))
          ;; ssget 不枚举顶层 INSERT 的属性。块定义由 entnext 顺序遍历，不能再递归重复提取。
          (if (and (assoc 410 ed) (member typ '("INSERT" "MINSERT")) (= (cdr (assoc 66 ed)) 1))
            (progn
              (setq a (entnext e))
              (while (and a (entget a) (/= (cdr (assoc 0 (entget a))) "SEQEND"))
                (cadtr:emit f a owner)
                (setq a (entnext a))))))))))

(defun cadtr:extract (path / f ss i e ed b nm fl)
  (setq cadtr:stat nil)
  (setq f (cadtr:openw path))
  (write-line (strcat "#ENC" cadtr:sep cadtr:enc) f)
  (write-line (strcat "#ACADVER" cadtr:sep (getvar "ACADVER")) f)
  ;; 模型空间 + 所有布局
  (if (setq ss (ssget "_X"))
    (progn
      (setq i 0)
      (repeat (sslength ss)
        (setq e (ssname ss (float i)) i (1+ i))
        (cadtr:emit f e (cond ((cdr (assoc 410 (entget e)))) ("MODEL"))))))
  ;; 保留普通块和 *U 动态块。跳过外参、空间记录、标注及原生表格的显示缓存。
  (setq b (tblnext "BLOCK" T))
  (while b
    (setq nm (cdr (assoc 2 b)) fl (cdr (assoc 70 b)))
    (if (and (= 0 (logand fl 28))
             (not (cadtr:display-block nm))
             (not (wcmatch (strcase nm) "`*MODEL_SPACE*,`*PAPER_SPACE*")))
      (progn
        (setq e (cdr (assoc -2 b)))
        (while e (cadtr:emit f e nm) (setq e (entnext e))))
      (if (/= 0 (logand fl 4)) (cadtr:cnt "XREF")))
    (setq b (tblnext "BLOCK")))
  (foreach p cadtr:stat
    (write-line (strcat "#STAT" cadtr:sep (car p) cadtr:sep (itoa (cdr p))) f))
  (write-line "#END" f)
  (close f)
  (princ "\n>>>CADTR EXTRACT DONE<<<")
  (princ))

;; ---------------- 按句柄回写与复检 ----------------
(defun cadtr:hex (h / n)
  (setq n 0)
  (foreach c (vl-string->list (strcase h))
    (setq n (+ (* n 16) (if (> c 64) (- c 55) (- c 48)))))
  n)

(defun cadtr:decode (s / acc p q h)
  (setq acc '())
  (while (setq p (vl-string-search (chr 2) s))
    (setq acc (cons (substr s 1 p) acc))
    (if (setq q (vl-string-search ";" s p))
      (progn
        (setq h (substr s (+ p 2) (- q p 1)))
        (setq acc (cons (if cadtr:uni (chr (cadtr:hex h)) (strcat "\\U+" h)) acc))
        (setq s (substr s (+ q 2))))
      (progn
        (setq acc (cons (substr s (+ p 2)) acc))
        (setq s ""))))
  (apply 'strcat (reverse (cons s acc))))

;; 将单行实体不支持的 \P 换行符替换为空格
(defun cadtr:strip-p (s)
  (if (not (or (vl-string-search ":\\" s) (vl-string-search "\\\\" s)))
    (while (vl-string-search "\\P" s) (setq s (vl-string-subst " " "\\P" s))))
  ;; 小写 \p 表示段落参数，不是换行符。

  s)

;; 获取 TEXT 的真实对齐点/插入点：
;; 在 AutoCAD DXF 中，当 72=0 且 73=0（默认左基线对齐）时，组码 11 恒存在且值为 (0.0 0.0 0.0)，真实坐标在组码 10！
;; 只有当 (or (/= h72 0) (/= h73 0)) 且组码 11 非零时，才使用组码 11。
(defun cadtr:text-ins (ed / h72 h73 p10 p11)
  (setq h72 (cond ((cdr (assoc 72 ed))) (0))
        h73 (cadtr:valign ed)
        p10 (cdr (assoc 10 ed))
        p11 (cdr (assoc 11 ed)))
  (if (and (or (/= h72 0) (/= h73 0))
           p11
           (not (and (< (abs (car p11)) 1e-6) (< (abs (cadr p11)) 1e-6))))
    p11
    p10))

;; 判断实体是否为模型空间顶层实体（块定义内部子实体绝不可使用 entmake+entdel，必须原位 entmod）
(defun cadtr:in-model-p (ed / own oed bnm)
  (setq own (cdr (assoc 330 ed)))
  (if own
    (progn
      (setq oed (entget own)
            bnm (strcase (cond ((cdr (assoc 2 oed))) (""))))
      (wcmatch bnm "`*MODEL_SPACE*"))
    (= (strcase (cond ((cdr (assoc 410 ed))) ("MODEL"))) "MODEL")))

;; MTEXT：删掉旧 1/3，在 AcDbMText 标记后插入 (3 . 200字)...(1 . 余下)
(defun cadtr:setm (ed s / pairs out done)
  (setq pairs '())
  (while (> (strlen s) 200)
    (setq pairs (cons (cons 3 (substr s 1 200)) pairs) s (substr s 201)))
  (setq pairs (reverse (cons (cons 1 s) pairs)))
  (setq ed (vl-remove-if '(lambda (x) (member (car x) '(1 3))) ed))
  (setq out '() done nil)
  (foreach it ed
    (setq out (cons it out))
    (if (and (not done) (= (car it) 100) (= (cdr it) "AcDbMText"))
      (setq out (append (reverse pairs) out) done T)))
  (setq out (reverse out))
  (if (not done) (setq out (append out pairs)))
  (entmod out))

;; 备份图层创建与克隆（仅对模型空间顶层 TEXT 和 MTEXT 实体克隆到隐藏图层 CADTR_ORIGINAL）
(defun cadtr:ensure-bklayer (/ ly ed)
  (if (not (tblsearch "LAYER" "CADTR_ORIGINAL"))
    (entmake (list '(0 . "LAYER")
                   '(100 . "AcDbSymbolTableRecord")
                   '(100 . "AcDbLayerTableRecord")
                   '(2 . "CADTR_ORIGINAL")
                   '(70 . 0)
                   '(62 . -8) ;; 负颜色号表示图层关闭（Off/隐藏）
                   '(6 . "Continuous")))))

(defun cadtr:backup-ent (ed / typ cl)
  (setq typ (cdr (assoc 0 ed)))
  (if (and (member typ '("TEXT" "MTEXT")) (cadtr:in-model-p ed))
    (progn
      (setq cl (vl-remove-if '(lambda (x) (member (car x) '(-1 5 330))) ed))
      (if (assoc 8 cl)
        (setq cl (subst '(8 . "CADTR_ORIGINAL") (assoc 8 cl) cl))
        (setq cl (append cl (list '(8 . "CADTR_ORIGINAL")))))
      (vl-catch-all-apply 'entmake (list cl)))))

;; 按分隔符切分字符串为列表
(defun cadtr:split (str delim / pos lst)
  (setq lst '())
  (while (setq pos (vl-string-search delim str))
    (setq lst (cons (substr str 1 pos) lst))
    (setq str (substr str (+ pos 1 (strlen delim)))))
  (reverse (cons str lst)))

;; 调用 AutoCAD 原生 (textbox ed) 精确测量单行文字在当前 SHX/TTF 字体下的真实几何物理宽度
(defun cadtr:tb-width (ed / tb w)
  (if (member (cdr (assoc 0 ed)) '("TEXT" "ATTRIB" "ATTDEF"))
    (progn
      (setq tb (vl-catch-all-apply 'textbox (list ed)))
      (if (and tb (not (vl-catch-all-error-p tb)) (listp tb) (car tb) (cadr tb))
        (progn
          (setq w (- (caadr tb) (caar tb)))
          (if (> w 0.01) w nil))
        nil))
    nil))

;; 按比例估算单行文本的视觉宽度（返回 h 的倍数；跳过 MTEXT 格式码并识别 \U+XXXX 与 UTF-8 中英文字符）
(defun cadtr:visual-width-ratio (s / lst w c nxt isutf8 hv i ch skip cnt code16)
  (setq lst (vl-string->list s)
        w   0.0
        isutf8 (> (length (vl-string->list (chr 20013))) 1))
  (while lst
    (setq c (car lst))
    (cond
      ;; 跳过花括号
      ((or (= c 123) (= c 125))
       (setq lst (cdr lst)))
      ;; 反斜杠转义或 MTEXT 格式控制码
      ((= c 92)
       (setq nxt (cadr lst))
       (cond
         ;; \{ \} \\ 转义字面字符
         ((or (= nxt 92) (= nxt 123) (= nxt 125))
          (setq w (+ w 0.45) lst (cddr lst)))
         ;; \U+XXXX Unicode 转义（7 字符）
         ((and (or (= nxt 85) (= nxt 117))
               (= (caddr lst) 43)
               (>= (length lst) 7))
          (setq code16 (strcat (chr (nth 3 lst)) (chr (nth 4 lst)) (chr (nth 5 lst)) (chr (nth 6 lst)))
                hv     (cadtr:hex code16)
                w      (+ w (if (>= hv 11904) 1.0 0.62)))
          (repeat 7 (setq lst (cdr lst))))
         ;; \A \C \F \H \Q \S \T \W \c \f \h \p 参数控制段，向后跳过至分号 ';'
         ((member nxt '(65 67 70 72 81 83 84 87 99 102 104 112))
          (setq lst (cddr lst) skip T cnt 0)
          (while (and lst skip (< cnt 48))
            (setq ch (car lst) lst (cdr lst) cnt (1+ cnt))
            (if (= ch 59) (setq skip nil))))
         ;; \P \L \O \K \~ 等双字符控制码
         (nxt (setq lst (cddr lst)))
         (T (setq lst (cdr lst)))))
      ;; Unicode 码位直出模式（c > 255）：汉字/全角（U+2E80 起）按 1 个字宽，
      ;; 越南语声调字母、西里尔、泰文等按普通字母 0.62，否则外语译文会被过度压窄
      ((> c 255)
       (setq w (+ w (if (>= c 11904) 1.0 0.62)) lst (cdr lst)))
      ;; 非 ASCII 字节（>= 128）。UTF-8 首字节 E3 起（U+3000 以上）是汉字和全角符号；
      ;; C0~E2 是拉丁扩展、西里尔、泰文和一般符号
      ((>= c 128)
       (if isutf8
         (cond ((>= c 227) (setq w (+ w 1.0)))
               ((>= c 192) (setq w (+ w 0.62))))
         (setq w (+ w 0.68)))
       (setq lst (cdr lst)))
      ;; M W @ % 宽字母
      ((member c '(77 87 64 37))
       (setq w (+ w 0.85) lst (cdr lst)))
      ;; I J 1 l i t f r 窄字母与常规标点空格
      ((member c '(73 74 49 108 105 116 102 114 46 44 58 59 45 47 40 41 91 93 39 124 32))
       (setq w (+ w 0.40) lst (cdr lst)))
      ;; 数字 0..9 与 m w
      ((or (and (>= c 48) (<= c 57)) (= c 109) (= c 119))
       (setq w (+ w 0.62) lst (cdr lst)))
      ;; 大写 A..Z
      ((and (>= c 65) (<= c 90))
       (setq w (+ w 0.70) lst (cdr lst)))
      ;; 其余小写与符号
      (T
       (setq w (+ w 0.56) lst (cdr lst)))))
  w)

;; 双向探测表格单元格四周边框线（同时支持 LINE 与 LWPOLYLINE，考虑对齐点与旋转角，返回 (list xleft xright ybot ytop)）
(defun cadtr:cell-bounds (e ed / typ ins h rot h71 h72 h73 mh xc yc halign pt1 pt2 ss i ent lent ltyp pts pprev xleft xright ybot ytop check-seg)
  (setq xleft nil xright nil ybot nil ytop nil)
  (setq rot (cond ((cdr (assoc 50 ed))) (0.0)))
  ;; 仅针对模型空间内水平正向文字（|sin rot|<0.05 且 cos rot>0.99）探测矩形线框，避免垂直 90° 标签被邻列竖线误压扁
  (if (and (cadtr:in-model-p ed) (< (abs (sin rot)) 0.05) (> (cos rot) 0.99))
    (progn
      (setq typ (cdr (assoc 0 ed))
            ins (if (= typ "MTEXT") (cdr (assoc 10 ed)) (cadtr:text-ins ed))
            h   (cond ((cdr (assoc 40 ed))) (2.5)))
      (if (and ins (> h 0.1))
        (progn
          (setq xc (car ins)
                yc (cadr ins))
          (if (= typ "MTEXT")
            (progn
              (setq h71 (cond ((cdr (assoc 71 ed))) (1))
                    mh  (cond ((cdr (assoc 43 ed))) (h)))
              (if (< mh h) (setq mh h))
              (cond
                ((member h71 '(1 2 3)) (setq yc (- (cadr ins) (* 0.50 mh))))
                ((member h71 '(7 8 9)) (setq yc (+ (cadr ins) (* 0.50 mh)))))
              (setq halign (cond
                             ((member h71 '(2 5 8)) "C")
                             ((member h71 '(3 6 9)) "R")
                             (T "L"))))
            (progn
              (setq h72 (cond ((cdr (assoc 72 ed))) (0))
                    h73 (cadtr:valign ed))
              (cond
                ((= h73 3) (setq yc (- (cadr ins) (* 0.48 h))))
                ((or (= h73 2) (= h72 4)) (setq yc (cadr ins)))
                (T (setq yc (+ (cadr ins) (* 0.48 h)))))
              (setq halign (cond
                             ((member h72 '(1 4)) "C")
                             ((= h72 2) "R")
                             (T "L")))))
          (setq pt1 (list (- xc (* 25.0 h)) (- yc (* 4.5 h)))
                pt2 (list (+ xc (* 38.0 h)) (+ yc (* 4.5 h))))
          (setq ss (vl-catch-all-apply 'ssget (list "_C" pt1 pt2 '((0 . "LINE,LWPOLYLINE")))))
          (if (and ss (not (vl-catch-all-error-p ss)))
            (progn
              (setq check-seg
                (lambda (pa pb / xa xb ya yb xmin xmax ymin ymax)
                  (if (and pa pb)
                    (progn
                      (setq xa (car pa) xb (car pb) ya (cadr pa) yb (cadr pb))
                      (if (< xa xb) (setq xmin xa xmax xb) (setq xmin xb xmax xa))
                      (if (< ya yb) (setq ymin ya ymax yb) (setq ymin yb ymax ya))
                      ;; 垂直边线检测（需跨越文字垂直中心 yc）
                      (if (and (< (abs (- xa xb)) (* 0.08 h))
                               (<= ymin (+ yc (* 0.35 h)))
                               (>= ymax (- yc (* 0.35 h))))
                        (progn
                          (cond
                            ((= halign "R")
                             (if (and (< xa (- xc (* 0.35 h))) (> xa (- xc (* 28.0 h))))
                               (if (or (null xleft) (> xa xleft)) (setq xleft xa)))
                             (if (and (> xa (- xc (* 0.20 h))) (< xa (+ xc (* 12.0 h))))
                               (if (or (null xright) (< xa xright)) (setq xright xa))))
                            ((= halign "C")
                             (if (and (< xa (- xc (* 0.20 h))) (> xa (- xc (* 25.0 h))))
                               (if (or (null xleft) (> xa xleft)) (setq xleft xa)))
                             (if (and (> xa (+ xc (* 0.20 h))) (< xa (+ xc (* 25.0 h))))
                               (if (or (null xright) (< xa xright)) (setq xright xa))))
                            (T
                             (if (and (< xa (+ xc (* 0.20 h))) (> xa (- xc (* 25.0 h))))
                               (if (or (null xleft) (> xa xleft)) (setq xleft xa)))
                             (if (and (> xa (+ xc (* 0.35 h))) (< xa (+ xc (* 38.0 h))))
                               (if (or (null xright) (< xa xright)) (setq xright xa)))))))
                      ;; 水平上下框线检测（需跨越文字水平参考点 xc）
                      (if (and (< (abs (- ya yb)) (* 0.08 h))
                               (<= xmin (+ xc (* 0.30 h)))
                               (>= xmax (- xc (* 0.30 h))))
                        (progn
                          (if (and (< ya (- yc (* 0.30 h))) (> ya (- yc (* 4.5 h))))
                            (if (or (null ybot) (> ya ybot)) (setq ybot ya)))
                          (if (and (> ya (+ yc (* 0.30 h))) (< ya (+ yc (* 4.5 h))))
                            (if (or (null ytop) (< ya ytop)) (setq ytop ya)))))))))
              (setq i 0)
              (repeat (sslength ss)
                (setq ent (ssname ss (float i)) i (1+ i))
                (if (/= ent e)
                  (progn
                    (setq lent (entget ent)
                          ltyp (cdr (assoc 0 lent)))
                    (cond
                      ((= ltyp "LINE")
                       (check-seg (cdr (assoc 10 lent)) (cdr (assoc 11 lent))))
                      ((= ltyp "LWPOLYLINE")
                       (setq pts '())
                       (foreach it lent
                         (if (= (car it) 10) (setq pts (cons (cdr it) pts))))
                       (setq pts (reverse pts))
                       (if (> (length pts) 1)
                         (progn
                           (setq pprev (car pts))
                           (foreach pcur (cdr pts)
                             (check-seg pprev pcur)
                             (setq pprev pcur))
                           (if (/= 0 (logand (cond ((cdr (assoc 70 lent))) (0)) 1))
                             (check-seg pprev (car pts))))))))))))))))
  (list xleft xright ybot ytop))

;; 方案四：双向探测单元格边框线，结合视觉宽度精确计算自适应字宽比（最低可至 0.42）
(defun cadtr:rayfit-wf (e ed s curwf hval / typ ins h bnds xleft xright wavail lines maxvis vr wreq reswf h71 h72)
  (if (not (cadtr:in-model-p ed))
    curwf
    (progn
      (setq typ    (cdr (assoc 0 ed))
            ins    (if (= typ "MTEXT") (cdr (assoc 10 ed)) (cadtr:text-ins ed))
            h      (* (cond ((cdr (assoc 40 ed))) (2.5)) (if (> hval 0.1) hval 1.0))
            bnds   (cadtr:cell-bounds e ed)
            xleft  (nth 0 bnds)
            xright (nth 1 bnds)
            h71    (cond ((cdr (assoc 71 ed))) (1))
            h72    (cond ((cdr (assoc 72 ed))) (0))
            wavail nil)
      (cond
        ((and xleft xright (> (- xright xleft) (* 1.4 h)))
         (setq wavail (* (- xright xleft) 0.90)))
        ((and ins xleft (or (= h72 2) (and (= typ "MTEXT") (member h71 '(3 6 9)))) (> (- (car ins) xleft) (* 1.2 h)))
         (setq wavail (* (- (car ins) xleft) 0.92)))
        ((and ins xright (> (- xright (car ins)) (* 1.2 h)))
         (setq wavail (* (- xright (car ins)) 0.92))))
      (if (and ins (> h 0.1) wavail)
        (progn
          (setq lines (cadtr:split s "\\P") maxvis 0.0)
          (foreach ln lines
            (setq vr (cadtr:visual-width-ratio ln))
            (if (> vr maxvis) (setq maxvis vr)))
          (setq wreq (* maxvis h))
          (if (> wreq wavail)
            (progn
              (setq reswf (/ wavail wreq))
              (if (< reswf 0.42) (setq reswf 0.42))
              (if (< reswf curwf) reswf curwf))
            curwf))
        curwf))))

;; 单行 TEXT 智能转 MTEXT（防偏移增强版：2D 线框约束 + 字高自适应 + entmakex 安全句柄创建 + 紧凑行距 0.78）
(defun cadtr:text2mtext (e ed s wval hval mask / ins oldh h rot lay sty col h72 h73 dy insMid bnds xleft xright ybot ytop worig xorigMid xcellMid ycellMid just lines nlines havail hmaxY maxvis vr wavail wreq mt pairs newent)
  (setq h72 (cond ((cdr (assoc 72 ed))) (0))
        h73 (cadtr:valign ed))
  ;; 若实体在块定义内，或属于 Aligned(3)/Middle(4)/Fit(5) 双点拉伸定位文字，绝不转 MTEXT，返回 nil 走原位 entmod
  (if (or (not (cadtr:in-model-p ed)) (member h72 '(3 4 5)))
    nil
    (progn
      (setq ins  (cadtr:text-ins ed)
            oldh (cond ((cdr (assoc 40 ed))) (2.5))
            h    (* oldh (if (> hval 0.1) hval 1.0))
            rot  (cond ((cdr (assoc 50 ed))) (0.0))
            lay  (cond ((cdr (assoc 8 ed))) ("0"))
            sty  (cond ((cdr (assoc 7 ed))) ("Standard"))
            col  (assoc 62 ed))
      (if (not (tblsearch "STYLE" sty)) (setq sty "Standard"))
      ;; 计算原单行文字的真实垂直几何中心 insMid，统一转为 MTEXT 垂直居中对齐 (71=4/5/6)
      (setq dy (cond
                 ((= h73 3) (* -0.48 oldh))
                 ((= h73 2) 0.0)
                 (T         (* 0.48 oldh))))
      (setq insMid (list (- (car ins) (* dy (sin rot)))
                         (+ (cadr ins) (* dy (cos rot)))
                         (cond ((caddr ins)) (0.0))))
      (setq just (cond
                   ((= h72 1) 5) ;; Middle-Center
                   ((= h72 2) 6) ;; Middle-Right
                   (T         4))) ;; Middle-Left
      ;; 2D 单元格线框探测（无条件探测水平文字所在表格框 [xleft, xright, ybot, ytop]）
      (setq bnds '(nil nil nil nil))
      (if (and (< (abs (sin rot)) 0.05) (> (cos rot) 0.99))
        (setq bnds (cadtr:cell-bounds e ed)))
      (setq xleft  (nth 0 bnds)
            xright (nth 1 bnds)
            ybot   (nth 2 bnds)
            ytop   (nth 3 bnds))
      ;; 表格内视觉居中左对齐文字的防右溢纠偏
      (if (and (= h72 0) xleft xright (> (- xright xleft) (* 1.6 oldh)))
        (progn
          (setq worig    (cadtr:tb-width ed)
                xcellMid (* 0.5 (+ xleft xright))
                xorigMid (+ (car insMid) (* 0.5 (cond (worig) ((* 2.0 oldh))))))
          (if (and (> (- (car insMid) xleft) (* 0.80 oldh))
                   (< (abs (- xorigMid xcellMid)) (* 0.28 (- xright xleft))))
            (setq insMid (list xcellMid (cadr insMid) (caddr insMid))
                  just   5)
            (if (> (- (car insMid) xleft) (* 0.65 oldh))
              (setq insMid (list (+ xleft (* 0.35 oldh)) (cadr insMid) (caddr insMid)))))))
      ;; 垂直行高防撑破：若存在上下水平框线 ybot/ytop，限制多行总高度在 86% 行高内
      (setq lines  (cadtr:split s "\\P")
            nlines (max 1 (length lines))
            maxvis 0.0)
      (foreach ln lines
        (setq vr (cadtr:visual-width-ratio ln))
        (if (> vr maxvis) (setq maxvis vr)))
      (if (and ybot ytop (> (- ytop ybot) (* 1.15 oldh)))
        (progn
          (setq havail (* 0.86 (- ytop ybot))
                hmaxY  (/ havail (+ 1.0 (* 1.30 (max 0 (- nlines 1))))))
          (if (> h hmaxY)
            (setq h (max (* 0.50 oldh) hmaxY)))
          ;; 在狭长单元格行高内，若文字垂直中心接近行中心则对齐行中点
          (if (< (- ytop ybot) (* 5.5 oldh))
            (progn
              (setq ycellMid (* 0.5 (+ ybot ytop)))
              (if (< (abs (- (cadr insMid) ycellMid)) (* 0.35 (- ytop ybot)))
                (setq insMid (list (car insMid) ycellMid (caddr insMid))))))))
      ;; 水平格宽二次紧缩校验：防止转成 MTEXT 后单行仍溢出左右框线
      (setq wavail nil)
      (cond
        ((and (= just 5) xleft xright (> (- xright xleft) (* 1.2 oldh)))
         (setq wavail (* (- xright xleft) 0.90)))
        ((and (= just 4) xright (> (- xright (car insMid)) (* 1.2 oldh)))
         (setq wavail (* (- xright (car insMid)) 0.92)))
        ((and (= just 6) xleft (> (- (car insMid) xleft) (* 1.2 oldh)))
         (setq wavail (* (- (car insMid) xleft) 0.92))))
      (if (and wavail (> maxvis 0.1) (> (* maxvis h wval) wavail))
        (progn
          (setq wval (max 0.42 (/ wavail (* maxvis h))))
          (if (> (* maxvis h wval) wavail)
            (setq h (max (* 0.52 oldh) (/ wavail (* maxvis wval)))))))
      (if (and (> wval 0.1) (< wval 0.99))
        (setq s (strcat "{\\W" (rtos wval 2 2) ";" s "}")))
      (setq mt (list
        '(0 . "MTEXT")
        '(100 . "AcDbEntity")
        (cons 8 lay)
        '(100 . "AcDbMText")
        (cons 10 insMid)
        (cons 40 h)
        '(41 . 0.0) ;; 关闭定宽自动乱折，严格按 Go 侧平衡 \P 换行
        (cons 71 just)
        (cons 50 rot)
        '(44 . 0.78) ;; 紧凑行距系数 0.78
        (cons 7 sty)))
      (if col (setq mt (append mt (list col))))
      (if mask (setq mt (append mt '((90 . 3) (63 . 256) (45 . 1.15)))))
      (setq pairs '())
      (while (> (strlen s) 200)
        (setq pairs (cons (cons 3 (substr s 1 200)) pairs) s (substr s 201)))
      (setq pairs (reverse (cons (cons 1 s) pairs)))
      (setq mt (append mt pairs))
      (setq newent (vl-catch-all-apply 'entmakex (list mt)))
      (if (and newent (not (vl-catch-all-error-p newent)) (= 'ENAME (type newent)))
        (progn
          (entdel e)
          ;; 严格校验原实体是否已被真正删除；若未删除，回滚新建 MTEXT 并返回 nil 走原位修改
          (if (entget e)
            (progn (entdel newent) nil)
            (progn (setq cadtr:last-h (cdr (assoc 5 (entget newent)))) T)))
        nil))))

;; 单行文字（TEXT / ATTRIB / ATTDEF / DIMENSION）原位替换 + 原生 (textbox) 二次精准防超框 + 垂直/水平防偏移纠偏
;; 仅修改 ATTDEF 的「标记」(组码2)——图纸上显示的就是它；
;; 刻意不动「默认」(组码1) 与「提示」(组码3)，保持属性定义模板原样。
(defun cadtr:mod-attdef (e ed s wval hval / newed)
  (setq newed ed)
  (if (assoc 2 newed)
    (setq newed (subst (cons 2 s) (assoc 2 newed) newed)))
  ;; 字宽(41) 与 字高(40) 按方案微调，保证不超框
  (if (and wval (> wval 0.1) (/= wval 1.0) (assoc 41 newed))
    (setq newed (subst (cons 41 wval) (assoc 41 newed) newed)))
  (if (and hval (> hval 0.1) (/= hval 1.0) (assoc 40 newed))
    (setq newed (subst (cons 40 (* (cdr (assoc 40 newed)) hval)) (assoc 40 newed) newed)))
  (entmod newed))

(defun cadtr:modsingle (e ed s wval hval mode / typ oldw neww oldh newh rot h72 h73 ins worig wnew bnds xleft xright ybot ytop wmax ratio dy dx p10 p11 xc yc insCen res)
  ;; 单行实体必须剥离 \P 换行符，防止字面量 \P 出现在图纸上
  (setq s     (cadtr:strip-p s)
        typ   (cdr (assoc 0 ed))
        oldh  (cond ((cdr (assoc 40 ed))) (2.5))
        newh  oldh
        oldw  (cond ((cdr (assoc 41 ed))) (1.0))
        neww  oldw
        rot   (cond ((cdr (assoc 50 ed))) (0.0))
        h72   (cond ((cdr (assoc 72 ed))) (0))
        h73   (cadtr:valign ed)
        worig (cadtr:tb-width ed))
  (if (and (> wval 0.1) (/= wval 1.0) (member typ '("TEXT" "ATTRIB" "ATTDEF")))
    (progn
      (setq neww (* oldw wval))
      (if (< neww 0.42) (setq neww 0.42))
      (if (assoc 41 ed)
        (setq ed (subst (cons 41 neww) (assoc 41 ed) ed))
        (setq ed (append ed (list (cons 41 neww)))))))
  (if (and (/= typ "DIMENSION") (> hval 0.1) (/= hval 1.0) (assoc 40 ed))
    (progn
      (setq newh (* oldh hval))
      (setq ed (subst (cons 40 newh) (assoc 40 ed) ed))))
  ;; 先把目标文本写入 ed 副本，以便用 (textbox ed) 精确测量替换后的真实物理宽度
  (if (assoc 1 ed)
    (setq ed (subst (cons 1 s) (assoc 1 ed) ed))
    (setq ed (append ed (list (cons 1 s)))))
  ;; 利用 AutoCAD 原生 (textbox) 进行几何宽度二次复核与自适应微调
  (setq xleft nil xright nil ybot nil ytop nil wnew nil)
  (if (and (member typ '("TEXT" "ATTRIB" "ATTDEF")) (not (member h72 '(3 5))))
    (progn
      (setq wnew   (cadtr:tb-width ed)
            bnds   (cadtr:cell-bounds e ed)
            xleft  (nth 0 bnds)
            xright (nth 1 bnds)
            ybot   (nth 2 bnds)
            ytop   (nth 3 bnds)
            wmax   nil)
      ;; 若有上下水平框线，限制放大字高不撑破单元格
      (if (and ybot ytop (> (- ytop ybot) (* 1.05 oldh)) (> newh (* 0.84 (- ytop ybot))))
        (progn
          (setq newh (max (* 0.55 oldh) (* 0.84 (- ytop ybot))))
          (if (assoc 40 ed) (setq ed (subst (cons 40 newh) (assoc 40 ed) ed)))
          (setq wnew (cadtr:tb-width ed))))
      (cond
        ((and xleft xright (> (- xright xleft) (* 1.4 oldh)))
         (setq wmax (* (- xright xleft) 0.90)))
        ((and (= h72 2) xleft (cadtr:text-ins ed) (> (- (car (cadtr:text-ins ed)) xleft) (* 1.4 oldh)))
         (setq wmax (* (- (car (cadtr:text-ins ed)) xleft) 0.92)))
        ((and xright (cadtr:text-ins ed) (> (- xright (car (cadtr:text-ins ed))) (* 1.4 oldh)))
         (setq wmax (* (- xright (car (cadtr:text-ins ed))) 0.92)))
        ((and worig (> worig (* 1.4 oldh)))
         (setq wmax (* worig 1.12))))
      (if (and wnew wmax (> wnew wmax) (> wnew 0.1))
        (progn
          (setq ratio (/ wmax wnew)
                neww  (* neww ratio))
          (if (< neww 0.42) (setq neww 0.42))
          (if (assoc 41 ed)
            (setq ed (subst (cons 41 neww) (assoc 41 ed) ed))
            (setq ed (append ed (list (cons 41 neww)))))
          ;; 若字宽压到 0.42 后仍然超框，再联动微缩字高 (最低至 0.60 * oldh)
          (setq wnew (cadtr:tb-width ed))
          (if (and wnew (> wnew wmax) (assoc 40 ed))
            (progn
              (setq newh (* newh (/ wmax wnew)))
              (if (< newh (* 0.60 oldh)) (setq newh (* 0.60 oldh)))
              (setq ed (subst (cons 40 newh) (assoc 40 ed) ed))
              (setq wnew (cadtr:tb-width ed))))))
      ;; 防偏移修正 1：字高缩小时保持文字在表格行内垂直居中不沉底（底部对齐向上微移，顶部对齐向下微移）
      (setq dy 0.0 dx 0.0)
      (if (< newh (* 0.98 oldh))
        (cond
          ((member h73 '(0 1)) (setq dy (* 0.48 (- oldh newh))))
          ((= h73 3)           (setq dy (* -0.48 (- oldh newh))))))
      ;; 防偏移修正 2：若原文字是左对齐 (h72=0) 但手工摆在单元格中间，替换长英文后向右溢出时自动左移回框内
      (if (and (= h72 0) (< (abs (sin rot)) 0.05) (> (cos rot) 0.99) wnew)
        (cond
          ((and xleft xright (> (+ (car (cadtr:text-ins ed)) wnew) (- xright (* 0.25 oldh))))
           (setq dx (- (max (+ xleft (* 0.30 oldh)) (- xright wnew (* 0.30 oldh)))
                       (car (cadtr:text-ins ed))))
           (if (> dx 0.0) (setq dx 0.0)))
          ((and (not (cadtr:in-model-p ed)) worig (> wnew (* worig 1.05)))
           (setq dx (* -0.32 (- wnew worig)))
           (if (< dx (* -0.85 oldh)) (setq dx (* -0.85 oldh))))))
      (if (or (> (abs dy) 1e-4) (> (abs dx) 1e-4))
        (progn
          (setq p10 (cdr (assoc 10 ed)))
          (if p10
            (setq ed (subst (cons 10 (list (+ (car p10) (- (* dx (cos rot)) (* dy (sin rot))))
                                           (+ (cadr p10) (+ (* dx (sin rot)) (* dy (cos rot))))
                                           (cond ((caddr p10)) (0.0))))
                            (assoc 10 ed) ed)))
          (if (and (or (/= h72 0) (/= h73 0)) (setq p11 (cdr (assoc 11 ed)))
                   (not (and (< (abs (car p11)) 1e-6) (< (abs (cadr p11)) 1e-6))))
            (setq ed (subst (cons 11 (list (+ (car p11) (- (* dx (cos rot)) (* dy (sin rot))))
                                           (+ (cadr p11) (+ (* dx (sin rot)) (* dy (cos rot))))
                                           (cond ((caddr p11)) (0.0))))
                            (assoc 11 ed) ed)))))))
  ;; center 模式（英译中居中对齐版）：精确计算几何中心点再切换 72=1, 73=2，彻底避免把原左下角点当中心点造成严重左偏/下沉
  (if (and (= mode "center") (= typ "TEXT") (not (member h72 '(3 5))))
    (progn
      (setq ins (cadtr:text-ins ed)
            xc  (car ins)
            yc  (cadr ins))
      (cond
        ((= h73 3) (setq yc (- (cadr ins) (* 0.48 newh))))
        ((or (= h73 2) (= h72 4)) (setq yc (cadr ins)))
        (T (setq yc (+ (cadr ins) (* 0.48 newh)))))
      (cond
        ((member h72 '(1 4)) (setq xc (car ins)))
        ((= h72 2) (if wnew (setq xc (- (car ins) (* 0.5 wnew)))))
        (T (if worig (setq xc (+ (car ins) (* 0.5 worig)))
             (if wnew (setq xc (+ (car ins) (* 0.5 wnew)))))))
      (if (and xleft xright (< (abs (sin rot)) 0.05) (> (cos rot) 0.99) (> (- xright xleft) (* 1.4 newh)))
        (setq xc (* 0.5 (+ xleft xright))))
      (if (and ybot ytop (< (abs (sin rot)) 0.05) (> (cos rot) 0.99) (< (- ytop ybot) (* 5.5 newh)))
        (setq yc (* 0.5 (+ ybot ytop))))
      (setq insCen (list xc yc (cond ((caddr ins)) (0.0))))
      (if (assoc 72 ed) (setq ed (subst '(72 . 1) (assoc 72 ed) ed)) (setq ed (append ed '((72 . 1)))))
      (if (assoc 73 ed) (setq ed (subst '(73 . 2) (assoc 73 ed) ed)) (setq ed (append ed '((73 . 2)))))
      (if (assoc 11 ed)
        (setq ed (subst (cons 11 insCen) (assoc 11 ed) ed))
        (setq ed (append ed (list (cons 11 insCen)))))))
  (setq res (entmod ed))
  ;; 保底：如果因附加组码导致 entmod 被拒，仅修改组码 1 确保文字 100% 替换成功
  (if (null res)
    (progn
      (setq ed (entget e))
      (if (assoc 1 ed)
        (setq res (entmod (subst (cons 1 s) (assoc 1 ed) ed)))
        (setq res (entmod (append ed (list (cons 1 s))))))))
  ;; 立即触发 entupd 刷新居中/对齐文字的内部几何起点 10，杜绝水平偏移
  (if res (vl-catch-all-apply 'entupd (list e)))
  res)

(defun cadtr:legacy-set (e s wf bkp hf mode / ed typ wval hval oldh curh bnds xleft xright ybot ytop lines nlines havail hmaxY maxvis vr wavail insMid p10 res)
  (setq ed (entget e))
  (if (null ed)
    nil
    (progn
      (setq typ (cdr (assoc 0 ed)))
      (setq wval (if wf (atof wf) 1.0))
      (if (or (<= wval 0.1) (> wval 1.5)) (setq wval 1.0))
      (setq hval (if hf (atof hf) 1.0))
      (if (or (<= hval 0.1) (> hval 1.5)) (setq hval 1.0))
      (if (null mode) (setq mode "width"))

      (if (= bkp "1") (cadtr:backup-ent ed))

      ;; 译成越南语/泰语/俄语等外语时：被翻译的文字改用 TrueType 样式（见 cadtr:unifont）。
      ;; 放在备份之后，备份图层里的原文仍保留原样式。
      (if (and cadtr:ustyle (member typ '("TEXT" "ATTRIB" "ATTDEF" "MTEXT")))
        (progn
          (setq ed (if (assoc 7 ed)
                     (subst (cons 7 cadtr:ustyle) (assoc 7 ed) ed)
                     (append ed (list (cons 7 cadtr:ustyle)))))
          (entmod ed)
          (setq ed (entget e))))

      ;; 射线探测方案
      (if (or (= mode "rayfit") (wcmatch mode "*ray*"))
        (setq wval (cadtr:rayfit-wf e ed s wval hval)))

      (cond
        ((= typ "MTEXT")
         (setq oldh (cond ((cdr (assoc 40 ed))) (2.5))
               curh (* oldh (if (> hval 0.1) hval 1.0))
               bnds (cadtr:cell-bounds e ed)
               xleft  (nth 0 bnds)
               xright (nth 1 bnds)
               ybot   (nth 2 bnds)
               ytop   (nth 3 bnds)
               lines  (cadtr:split s "\\P")
               nlines (max 1 (length lines))
               maxvis 0.0)
         (foreach ln lines
           (setq vr (cadtr:visual-width-ratio ln))
           (if (> vr maxvis) (setq maxvis vr)))
         ;; 若在封闭行框内，按上下框线高度自动封顶多行字高并设置紧凑行距 0.78
         (if (and ybot ytop (> (- ytop ybot) (* 1.15 oldh)))
           (progn
             (setq havail (* 0.86 (- ytop ybot))
                   hmaxY  (/ havail (+ 1.0 (* 1.30 (max 0 (- nlines 1))))))
             (if (> curh hmaxY)
               (setq curh (max (* 0.50 oldh) hmaxY)))))
         ;; 若在封闭列框内，紧缩字宽防止右侧溢出
         (setq wavail nil)
         (if (and xleft xright (> (- xright xleft) (* 1.3 oldh)))
           (setq wavail (* (- xright xleft) 0.90))
           (if (and xright (setq p10 (cdr (assoc 10 ed))) (> (- xright (car p10)) (* 1.3 oldh)))
             (setq wavail (* (- xright (car p10)) 0.92))))
         (if (and wavail (> maxvis 0.1) (> (* maxvis curh wval) wavail))
           (progn
             (setq wval (max 0.42 (/ wavail (* maxvis curh))))
             (if (> (* maxvis curh wval) wavail)
               (setq curh (max (* 0.52 oldh) (/ wavail (* maxvis wval)))))))
         ;; 写回字高 40
         (if (and (/= curh oldh) (assoc 40 ed))
           (setq ed (subst (cons 40 curh) (assoc 40 ed) ed)))
         ;; 修复 MTEXT 列宽 41：含主动换行 \P 时清零 41 防止二次乱折；单行若继承窄列宽 41 时放宽至单元格宽
         (if (vl-string-search "\\P" s)
           (progn
             (if (assoc 41 ed) (setq ed (subst '(41 . 0.0) (assoc 41 ed) ed)) (setq ed (append ed '((41 . 0.0)))))
             (if (assoc 44 ed) (setq ed (subst '(44 . 0.78) (assoc 44 ed) ed)) (setq ed (append ed '((44 . 0.78))))))
           (if wavail
             (if (assoc 41 ed) (setq ed (subst (cons 41 wavail) (assoc 41 ed) ed)) (setq ed (append ed (list (cons 41 wavail)))))))
         ;; 居中对齐 (center 模式)
         (if (= mode "center")
           (progn
             (if (assoc 71 ed)
               (setq ed (subst '(71 . 5) (assoc 71 ed) ed))
               (setq ed (append ed '((71 . 5)))))
             (if (and xleft xright ybot ytop (< (- ytop ybot) (* 5.5 oldh)) (assoc 10 ed))
               (progn
                 (setq insMid (list (* 0.5 (+ xleft xright)) (* 0.5 (+ ybot ytop)) (cond ((caddr (cdr (assoc 10 ed)))) (0.0))))
                 (setq ed (subst (cons 10 insMid) (assoc 10 ed) ed))))))
         ;; 背景遮罩 (90 . 3 使用图纸背景色全遮蔽)
         (if (or (= mode "mask") (wcmatch mode "*mask*"))
           (progn
             (if (assoc 90 ed) (setq ed (subst '(90 . 3) (assoc 90 ed) ed)) (setq ed (append ed '((90 . 3)))))
             (if (assoc 63 ed) (setq ed (subst '(63 . 256) (assoc 63 ed) ed)) (setq ed (append ed '((63 . 256)))))
             (if (assoc 45 ed) (setq ed (subst '(45 . 1.15) (assoc 45 ed) ed)) (setq ed (append ed '((45 . 1.15)))))))
         ;; 字宽包裹
         (if (and (> wval 0.1) (/= wval 1.0))
           (setq s (strcat "{\\W" (rtos wval 2 2) ";" s "}")))
         (setq res (cadtr:setm ed s))
         (if (null res)
           (setq res (cadtr:setm (entget e) s)))
         res)

        ((member typ '("TEXT" "ATTRIB" "ATTDEF" "DIMENSION"))
         (if (= typ "ATTDEF")
           ;; ATTDEF 只改「标记」(组码2)，见 cadtr:mod-attdef
           (cadtr:mod-attdef e ed (cadtr:strip-p s) wval hval)
           (if (and (= typ "TEXT") (vl-string-search "\\P" s) (cadtr:in-model-p ed))
             (if (not (cadtr:text2mtext e ed s wval hval (or (= mode "mask") (wcmatch mode "*mask*"))))
               (cadtr:modsingle e ed (cadtr:strip-p s) wval hval mode)
               T)
             (cadtr:modsingle e ed (cadtr:strip-p s) wval hval mode))))

        ((member typ '("MULTILEADER" "MLEADER"))
         (if (assoc 304 ed)
           (entmod (subst (cons 304 s) (assoc 304 ed) ed))
           nil))

        (T nil)))))

;; 智能排版使用数据库坐标。Core Console 下用交叉框选 _C 会漏掉视口外的边线。
;; 先将每个模型/布局的水平、垂直线段建树。结点存 (线段 左 右 最低 最高)，
;; 线段存 (固定坐标 起点 终点)，按坐标有序，同时按跨度剪枝。
(defun cadtr:val (k ed d / p)
  (if (setq p (assoc k ed)) (cdr p) d))

(defun cadtr:put (k v ed / p)
  (if (setq p (assoc k ed)) (subst (cons k v) p ed) (append ed (list (cons k v)))))

(defun cadtr:valign (ed)
  (cadtr:val (if (member (cdr (assoc 0 ed)) '("ATTDEF" "ATTRIB")) 74 73) ed 0))

(defun cadtr:flat (ed / r n)
  (setq r (cadtr:val 50 ed 0.0) n (cadtr:val 210 ed '(0.0 0.0 1.0)))
  (and (< (abs (sin r)) 1e-5) (> (cos r) 0.99999)
       (equal n '(0.0 0.0 1.0) 1e-6)
       (= 0 (logand 6 (if (= "MTEXT" (cdr (assoc 0 ed))) 0 (cadtr:val 71 ed 0))))))

;; 正交旋转的字仍以原对齐点为准。局部 x 沿文字基线，局部 y 沿字高。
;; 不用 UCS、屏幕坐标和近似斜框，避免把镜像、竖排和倾斜文字当横排。
(defun cadtr:quarter (ed / mt r n d)
  (setq mt (= "MTEXT" (cdr (assoc 0 ed))) r (cadtr:val 50 ed 0.0)
        n (cadtr:val 210 ed '(0.0 0.0 1.0)))
  (if (and (equal n '(0.0 0.0 1.0) 1e-7)
           (if mt (/= 3 (cadtr:val 72 ed 5)) (= 0 (logand 6 (cadtr:val 71 ed 0)))))
    (progn
      (if (and mt (setq d (cdr (assoc 11 ed)))) (setq r (atan (cadr d) (car d))))
      (cond ((< (abs (sin r)) 1e-7) (if (> (cos r) 0.0) 0 2))
            ((< (abs (cos r)) 1e-7) (if (> (sin r) 0.0) 1 3))))))

;; 由世界坐标到排版坐标。传 4-q 表示逆变换，Z 值原样保留。
(defun cadtr:turn-point (p q / x y z)
  (setq x (car p) y (cadr p) z (cond ((caddr p)) (0.0)))
  (cond ((= q 1) (list y (- x) z)) ((= q 2) (list (- x) (- y) z))
        ((= q 3) (list (- y) x z)) (T p)))

(defun cadtr:turn-box (box q / l r b a)
  (if box
    (progn
      (setq l (car box) r (cadr box) b (nth 2 box) a (nth 3 box))
      (cond ((= q 1) (list b a (- r) (- l))) ((= q 2) (list (- r) (- l) (- a) (- b)))
            ((= q 3) (list (- a) (- b) l r)) (T box)))))

(defun cadtr:by-coord (a b)
  (cond ((/= (car a) (car b)) (< (car a) (car b)))
        ((/= (cadr a) (cadr b)) (< (cadr a) (cadr b)))
        ((/= (caddr a) (caddr b)) (< (caddr a) (caddr b)))
        ;; 同一外包框内的两条对角线不能被 vl-sort 合并。
        ((and (nth 4 a) (equal (nth 3 a) (nth 3 b))) (< (nth 4 a) (nth 4 b)))
        (T (and (nth 3 a) (nth 3 b) (< (nth 3 a) (nth 3 b))))))

(defun cadtr:build-node (n / k a s b mn mx right)
  (if (> n 0)
    (progn
      (setq k (fix (/ n 2)) a (cadtr:build-node k)
            s (car cadtr:pending-edges) cadtr:pending-edges (cdr cadtr:pending-edges)
            b (cadtr:build-node (- n k 1))
            mn (cadr s) mx (caddr s))
      (if a (setq mn (min mn (nth 3 a)) mx (max mx (nth 4 a))))
      (if b (setq mn (min mn (nth 3 b)) mx (max mx (nth 4 b))))
      ;; 斜线和圆还有横向跨度，保留子树最右端以跳过远离文字的图形。
      (if (nth 4 s)
        (progn
          (setq right (nth 3 s))
          (if a (setq right (max right (nth 5 a))))
          (if b (setq right (max right (nth 5 b))))
          (list s a b mn mx right))
        (list s a b mn mx)))))

(defun cadtr:edge-tree (segs / cadtr:pending-edges)
  (if segs
    (progn
      (setq cadtr:pending-edges (vl-sort segs 'cadtr:by-coord))
      (cadtr:build-node (length cadtr:pending-edges)))))

(defun cadtr:near (tree lo hi cross plus / seg a b found)
  (if (and tree (<= (nth 3 tree) cross) (>= (nth 4 tree) cross))
    (progn
      (setq seg (car tree) a (cadr tree) b (caddr tree))
      (cond
        ((< (car seg) lo) (cadtr:near b lo hi cross plus))
        ((> (car seg) hi) (cadtr:near a lo hi cross plus))
        ((setq found (cadtr:near (if plus a b) lo hi cross plus)) found)
        ((and (<= (cadr seg) cross) (>= (caddr seg) cross)) seg)
        (T (cadtr:near (if plus b a) lo hi cross plus))))))

;; 如果同格还有另一处文字，不能把整格空间都分给当前文字。
(defun cadtr:other-note (tree xl xr yb yt me / pt)
  (and tree (< (nth 3 tree) yt) (> (nth 4 tree) yb)
       (setq pt (car tree))
       (or (and (> (car pt) xl) (< (car pt) xr) (> (cadr pt) yb) (< (cadr pt) yt)
                (/= me (nth 3 pt)))
           (and (> (car pt) xl) (cadtr:other-note (cadr tree) xl xr yb yt me))
           (and (< (car pt) xr) (cadtr:other-note (caddr tree) xl xr yb yt me)))))

(defun cadtr:add-edge (pa pb / xa xb ya yb)
  (if (and pa pb)
    (progn
      (setq xa (car pa) xb (car pb) ya (cadr pa) yb (cadr pb))
      (if cadtr:collect
        (setq cadtr:cover (cadtr:join-box cadtr:cover (list (min xa xb) (max xa xb) (min ya yb) (max ya yb)))))
      (cond
        ((and (< (abs (- xa xb)) 1e-5) (> (abs (- ya yb)) 1e-5))
         (setq cadtr:vv (cons (list xa (min ya yb) (max ya yb)) cadtr:vv)))
        ((and (< (abs (- ya yb)) 1e-5) (> (abs (- xa xb)) 1e-5))
         (setq cadtr:hh (cons (list ya (min xa xb) (max xa xb)) cadtr:hh)))
        ((and cadtr:ink (/= xa xb) (/= ya yb))
         (setq cadtr:symbols
           (cons (list (min xa xb) (min ya yb) (max ya yb) (max xa xb)
                       (if (equal (< xa xb) (< ya yb)) 1 -1)) cadtr:symbols)))))))

(defun cadtr:add-poly (ed / first prev p curved item)
  (foreach item ed
    (cond
      ((= 10 (car item))
       (setq p (cdr item))
       (if (and prev (not curved)) (cadtr:add-edge prev p))
       (if (not first) (setq first p))
       (setq prev p curved nil))
      ((= 42 (car item)) (setq curved (> (abs (cdr item)) 1e-8)))))
  (if (and (not curved) (/= 0 (logand 1 (cadtr:val 70 ed 0))))
    (cadtr:add-edge prev first)))

(defun cadtr:grid-add (ed / typ p x y r cadtr:ink cadtr:collect)
  (if (and ed (/= 1 (cadtr:val 60 ed 0))
           (/= "CADTR_ORIGINAL" (strcase (cadtr:val 8 ed "")))
           (not (and (wcmatch (strcase (cadtr:val 8 ed "")) "CADTR_REVIEW_*")
                     (cadtr:marker-p (cdr (assoc -1 ed))))))
    (progn
      (setq typ (cdr (assoc 0 ed))
            cadtr:ink (and (member typ '("LINE" "LWPOLYLINE" "CIRCLE")) (cadtr:plot-layer-p ed))
            cadtr:collect (and cadtr:workspace cadtr:ink))
      (cond
        ((= typ "LINE") (cadtr:add-edge (cdr (assoc 10 ed)) (cdr (assoc 11 ed))))
        ((and cadtr:ink (= typ "CIRCLE") (setq r (cdr (assoc 40 ed))) (> r 0.0)
              (equal (cadtr:val 210 ed '(0.0 0.0 1.0)) '(0.0 0.0 1.0) 1e-7))
         (setq p (cdr (assoc 10 ed)) x (car p) y (cadr p)
               cadtr:symbols (cons (list (- x r) (- y r) (+ y r) (+ x r) 0) cadtr:symbols)))
        ((= typ "LWPOLYLINE")
         (if (equal (cadtr:val 210 ed '(0.0 0.0 1.0)) '(0.0 0.0 1.0) 1e-6)
           (cadtr:add-poly ed)))
        ((member typ '("TEXT" "MTEXT" "INSERT" "ATTDEF" "ATTRIB"))
         (setq p (if (member typ '("MTEXT" "INSERT")) (cdr (assoc 10 ed)) (cadtr:text-ins ed)))
         (if p (setq cadtr:pp (cons (list (car p) (cadr p) (cadr p) (cdr (assoc 5 ed))) cadtr:pp))))))))

(defun cadtr:build-grid (layout / ss i ed cadtr:hh cadtr:vv cadtr:pp cadtr:cover cadtr:symbols
                          cadtr:workspace cadtr:last-layer cadtr:printable)
  (setq cadtr:workspace T)
  ;; 用 410 的真实值判归属。布局名可能含通配符，不能直接用于 ssget 过滤。
  (if (setq ss (ssget "_X" '((0 . "LINE,LWPOLYLINE,CIRCLE,TEXT,MTEXT,INSERT,ATTDEF"))))
    (progn
      (setq i 0)
      (repeat (sslength ss)
        (setq ed (entget (ssname ss (float i))) i (1+ i))
        (if (equal layout (cdr (assoc 410 ed))) (cadtr:grid-add ed)))))
  (list layout (cadtr:edge-tree cadtr:vv) (cadtr:edge-tree cadtr:hh) (cadtr:edge-tree cadtr:pp)
        cadtr:cover (cadtr:edge-tree cadtr:symbols)))

;; 静态块只在其自身坐标系量净空。块内不能换实体、增加标记或借用外部线框。
(defun cadtr:static-block (ed / owner rec name data dict)
  (if (and (member (cdr (assoc 0 ed)) '("TEXT" "MTEXT"))
           (setq owner (cdr (assoc 330 ed))) (setq rec (entget owner))
           (= "BLOCK_RECORD" (cdr (assoc 0 rec))) (setq name (cdr (assoc 2 rec)))
           (/= "*" (substr name 1 1)) (setq data (tblsearch "BLOCK" name))
           (= 0 (logand 29 (cadtr:val 70 data 0)))
           (not (and (setq dict (cdr (assoc 360 rec)))
                     (dictsearch dict "ACAD_ENHANCEDBLOCK"))))
    name))

(defun cadtr:block-grid (key name / e cadtr:hh cadtr:vv cadtr:pp cadtr:symbols cadtr:last-layer cadtr:printable)
  (setq e (cdr (assoc -2 (tblsearch "BLOCK" name))))
  (while e
    (cadtr:grid-add (entget e))
    (setq e (entnext e)))
  (list key (cadtr:edge-tree cadtr:vv) (cadtr:edge-tree cadtr:hh) (cadtr:edge-tree cadtr:pp)
        nil (cadtr:edge-tree cadtr:symbols)))

(defun cadtr:encloses (seg lo hi tol)
  (and (<= (cadr seg) (+ lo tol)) (>= (caddr seg) (- hi tol))))

(defun cadtr:frame (ed x y h / layout block grid v u l r b a xl xr yb yt tol q p dx dy tall)
  (if (and (setq q (cadtr:quarter ed)) (> h 1e-6)
           (or (setq layout (cdr (assoc 410 ed)))
               (and (setq block (cadtr:static-block ed)) (setq layout (strcat cadtr:sep "B" block)))))
    (progn
      (if (not (setq grid (assoc layout cadtr:grids)))
        (setq grid (if block (cadtr:block-grid layout block) (cadtr:build-grid layout))
              cadtr:grids (cons grid cadtr:grids)))
      ;; 边索引仅构建一份。查找时对调搜索距离，命中后将四边转回基线坐标。
      (setq v (nth 1 grid) u (nth 2 grid) tol (* 0.06 h)
            p (cadtr:turn-point (list x y) (- 4 q)) x (car p) y (cadr p)
            tall (member q '(1 3)) dx (* h (if tall 8 120)) dy (* h (if tall 120 8)))
      ;; 不能把接线或单根引线误当单元格。四条边必须基本闭合。
      (if (and (setq l (cadtr:near v (- x dx) (- x tol) y nil))
               (setq r (cadtr:near v (+ x tol) (+ x dx) y T))
               (setq b (cadtr:near u (- y dy) (- y tol) x nil))
               (setq a (cadtr:near u (+ y tol) (+ y dy) x T)))
        (progn
          (setq xl (car l) xr (car r) yb (car b) yt (car a))
          (if (and (> (- xr xl) (* (if tall 0.98 0.7) h)) (> (- yt yb) (* (if tall 0.7 0.98) h))
                   (cadtr:encloses l yb yt tol) (cadtr:encloses r yb yt tol)
                   (cadtr:encloses b xl xr tol) (cadtr:encloses a xl xr tol)
                   (not (cadtr:other-note (nth 3 grid) (+ xl tol) (- xr tol) (+ yb tol) (- yt tol)
                           (cadtr:val 5 (cadtr:layout-ed ed) (cdr (assoc 5 ed))))))
            (append (cadtr:turn-box (list xl xr yb yt) q) (list (nth 5 grid)))))))))

;; 以真正的对齐点为基准，不能把左对齐的可用宽度当成整个格宽。
(defun cadtr:room-x (frame x ha pad / l r)
  (setq l (+ (car frame) pad) r (- (cadr frame) pad))
  (max 0.0 (cond ((= ha 1) (* 2.0 (min (- x l) (- r x))))
                 ((= ha 2) (- x l))
                 (T (- r x)))))

(defun cadtr:room-y (frame y va pad / b a)
  (setq b (+ (nth 2 frame) pad) a (- (nth 3 frame) pad))
  (max 0.0 (cond ((= va 1) (* 2.0 (min (- y b) (- a y))))
                 ((= va 2) (- a y))
                 (T (- y b)))))


;; 校对标记只在成品顶层空间创建。图层始终新建且不打印，不占用同名用户图层。
;; 清理时核对签名、初始图层和实体自己的句柄，避免误删用户同层图形或复制品。
(setq *cadtr-mark-review* T)

(defun cadtr:marker-p (e / ed data)
  (and (setq ed (entget e '("CADTR_REVIEW_V1")))
       (member (cdr (assoc 0 ed)) '("CIRCLE" "TEXT" "LWPOLYLINE"))
       (setq data (assoc "CADTR_REVIEW_V1" (cdr (assoc -3 ed))))
       (equal (nth 1 data) '(1000 . "CADTrans/Review/1"))
       (equal (nth 2 data) (cons 1000 (cdr (assoc 8 ed))))
       (equal (nth 3 data) (cons 1000 (cdr (assoc 5 ed))))))

(defun cadtr:marker-layer (/ n lay e)
  (if (null cadtr:rlayer)
    (progn
      (setq n 1 lay "CADTR_REVIEW_1")
      (while (tblsearch "LAYER" lay)
        (setq n (1+ n) lay (strcat "CADTR_REVIEW_" (itoa n))))
      (if (and (or (tblsearch "APPID" "CADTR_REVIEW_V1") (regapp "CADTR_REVIEW_V1"))
               (entmake (list '(0 . "LAYER") '(100 . "AcDbSymbolTableRecord")
                              '(100 . "AcDbLayerTableRecord") (cons 2 lay) '(70 . 0)
                              '(62 . 1) '(6 . "Continuous") '(290 . 0)))
               (setq e (tblobjname "LAYER" lay))
               (= 0 (cdr (assoc 290 (entget e)))))
        (setq cadtr:rlayer lay)
        (setq cadtr:rlayer ""))))
  (if (/= cadtr:rlayer "") cadtr:rlayer))

(defun cadtr:layout-ed (ed / own)
  (if (and (= (cdr (assoc 0 ed)) "ATTRIB") (setq own (cdr (assoc 330 ed))))
    (setq ed (entget own)))
  (if (assoc 410 ed) ed))

(defun cadtr:erase-marker (e / ed model moved result)
  ;; 2024 对非当前图纸空间的 entdel 会返回 nil。仅对已核验或刚创建的标记，
  ;; 先将其移至模型空间再删；失败则原位还原。禁止切换 CTAB，新布局会自动生成视口。
  (setq ed (entget e))
  (if ed
    (progn
      (setq result (vl-catch-all-apply 'entdel (list e)))
      (if (and (entget e) (= 1 (cadtr:val 67 ed 0))
               (setq model (entget (tblobjname "BLOCK" "*Model_Space")))
               (assoc 330 model) (assoc 410 model))
        (progn
          (setq moved (cadtr:put 330 (cdr (assoc 330 model))
                        (cadtr:put 410 (cdr (assoc 410 model)) (cadtr:put 67 0 ed))))
          (if (entmod moved)
            (progn
              (setq result (vl-catch-all-apply 'entdel (list e)))
              (if (entget e) (entmod ed))))))))
  (not (entget e)))

(defun cadtr:add-marker (space typ data rid / e ed own xd ok)
  (setq e (entmakex (append (list (cons 0 typ) '(100 . "AcDbEntity")
                                  (cons 67 (cadtr:val 67 space 0)) (assoc 410 space)
                                  (cons 8 cadtr:rlayer)) data)))
  (if e
    (progn
      (setq ed (entget e) own (cdr (assoc 5 ed))
            xd (list -3 (list "CADTR_REVIEW_V1" '(1000 . "CADTrans/Review/1")
                             (cons 1000 cadtr:rlayer) (cons 1000 own) (cons 1000 rid))))
      (if (and (equal (assoc 410 space) (assoc 410 ed))
               (equal (assoc 330 space) (assoc 330 ed)))
        (setq ok (vl-catch-all-apply 'entmod (list (append ed (list xd))))))
      (if (and ok (not (vl-catch-all-error-p ok)) (cadtr:marker-p e))
        own
        (progn (cadtr:erase-marker e) nil)))))

;; 即使图层不打印，向外伸出的标记仍会改变“范围 / 布满”的出图比例。
;; 只采用当前空间中可见、可打印的原始线端点和目标文字范围作保守内界。
;; 不依赖 EXTMIN/EXTMAX，删除或缩短对象后它们可能一直保持旧值。
(defun cadtr:join-box (a b)
  (cond ((not a) b) ((not b) a)
        (T (list (min (car a) (car b)) (max (cadr a) (cadr b))
                 (min (nth 2 a) (nth 2 b)) (max (nth 3 a) (nth 3 b))))))

(defun cadtr:plot-layer-p (ed / layer data)
  (setq layer (cdr (assoc 8 ed)))
  (if (not (equal layer cadtr:last-layer))
    (setq cadtr:last-layer layer data (entget (tblobjname "LAYER" layer))
          cadtr:printable (and data (/= 0 (cadtr:val 290 data 1)) (> (cadtr:val 62 data 7) 0)
                               (= 0 (logand 1 (cadtr:val 70 data 0))))))
  cadtr:printable)

(defun cadtr:note-box (ed / q)
  (if (setq q (cadtr:quarter ed))
    (cadtr:turn-box (cadtr:local-ink ed q) (- 4 q))))

(defun cadtr:local-ink (ed q / typ p tb w h a x y)
  (if (and q (setq p (cdr (assoc 10 ed))))
    (progn
      (setq typ (cdr (assoc 0 ed)) p (cadtr:turn-point p q))
      (cond
        ((member typ '("TEXT" "ATTRIB" "ATTDEF"))
         (setq tb (vl-catch-all-apply 'textbox (list ed)))
         (if (and tb (not (vl-catch-all-error-p tb)))
           (list (+ (car p) (caar tb)) (+ (car p) (caadr tb))
                 (+ (cadr p) (cadar tb)) (+ (cadr p) (cadadr tb)))))
        ((= typ "MTEXT")
         (setq a (1- (cadtr:val 71 ed 1)) w (cadtr:val 42 ed 0.0) h (cadtr:val 43 ed 0.0)
               x (- (car p) (* 0.5 (rem a 3) w)) y (+ (cadr p) (* 0.5 (fix (/ a 3)) h)))
         (list x (+ x w) (- y h) y))))))

;; 2024 的 PDF 驱动可能把不打印层上 TEXT 编号的字体沿用到后续文字和原生表格。
;; 编号改用独立的矢量笔画，每字一条轻量多段线，无样式、字体或块定义依赖。
(setq cadtr:review-glyphs
  '(("R" (0 0) (0 10) (5 10) (6 9) (6 6) (5 5) (0 5) (2 5) (6 0))
    ("0" (1 0) (0 1) (0 9) (1 10) (5 10) (6 9) (6 1) (5 0) (1 0))
    ("1" (0 8) (3 10) (3 0) (0 0) (6 0))
    ("2" (0 8) (0 9) (1 10) (5 10) (6 9) (6 7) (0 1) (0 0) (6 0))
    ("3" (0 9) (1 10) (5 10) (6 9) (6 6) (5 5) (2 5) (5 5) (6 4) (6 1) (5 0) (1 0) (0 1))
    ("4" (5 0) (5 10) (0 3) (6 3))
    ("5" (6 10) (0 10) (0 5) (5 5) (6 4) (6 1) (5 0) (1 0) (0 1))
    ("6" (6 9) (5 10) (1 10) (0 9) (0 1) (1 0) (5 0) (6 1) (6 4) (5 5) (1 5) (0 4))
    ("7" (0 10) (6 10) (2 0))
    ("8" (1 5) (0 6) (0 9) (1 10) (5 10) (6 9) (6 6) (5 5) (1 5)
         (0 4) (0 1) (1 0) (5 0) (6 1) (6 4) (5 5))
    ("9" (0 1) (1 0) (5 0) (6 1) (6 9) (5 10) (1 10) (0 9) (0 6) (1 5) (5 5) (6 6))))

(defun cadtr:review-glyph (rid i mark / pts h p x y)
  (setq pts (cdr (assoc (substr rid i 1) cadtr:review-glyphs))
        h (nth 3 mark) p (nth 2 mark) x (+ (car p) (* (1- i) 0.86 h)) y (cadr p))
  (append (list '(100 . "AcDbPolyline") (cons 90 (length pts)) '(70 . 0)
                (cons 43 (* 0.055 h)) (cons 38 (caddr p)))
          (mapcar '(lambda (pt) (list 10 (+ x (* 0.10 h (car pt))) (+ y (* 0.10 h (cadr pt))))) pts)))

(defun cadtr:bounded-mark (ed space p h rid / layout grid box ink w d m r x y z lh tw tx ty above below)
  (setq layout (cdr (assoc 410 space)))
  (if (not (setq grid (assoc layout cadtr:grids)))
    (setq grid (cadtr:build-grid layout) cadtr:grids (cons grid cadtr:grids)))
  (setq ink (cadtr:note-box ed))
  (if (setq box (cadtr:join-box (nth 4 grid) ink))
    (progn
      (setq w (- (cadr box) (car box)) d (- (nth 3 box) (nth 2 box)) z (cond ((caddr p)) (0.0))
            m (min (* 0.10 h) (* 0.05 w) (* 0.05 d)) r (min (* 0.85 h) (* 0.40 w) (* 0.40 d))
            x (max (+ (car box) r m) (min (car p) (- (cadr box) r m)))
            y (max (+ (nth 2 box) r m) (min (cadr p) (- (nth 3 box) r m)))
            tw (- (* (strlen rid) 0.86) 0.26)
            lh (min (* 0.82 h) (/ (* w 0.84) tw) (* d 0.84)))
      (if (and (> lh (* h 0.25)) (> r (* 0.20 h))
               (< (abs (- x (car p))) (* h 1.3)) (< (abs (- y (cadr p))) (* h 1.3)))
        (progn
          (setq tx (if (> (+ x r (* tw lh) m) (cadr box)) (- x r (* tw lh)) (+ x r))
                ;; 给大写字母顶部和下降部留出空隙，较长的多行文字仍以原定位点为准。
                above (if ink (max (+ y r) (min (+ y (* 1.35 h)) (+ (nth 3 ink) (* 0.18 h)))) (+ y r))
                below (if ink (min (- y r) (max (- y (* 1.35 h)) (- (nth 2 ink) (* 0.18 h)))) (- y r))
                ty (if (> (+ above lh m) (nth 3 box)) (- below lh) above)
                tx (max (+ (car box) m) (min tx (- (cadr box) m (* lh tw))))
                ty (max (+ (nth 2 box) m) (min ty (- (nth 3 box) m lh))))
          (list (list x y z) r (list tx ty z) lh))))))

(defun cadtr:mark (ed p h rid / space mark a b made i ok)
  ;; 块定义坐标属于块本身，不能直接用作模型空间坐标。无可靠空间时只写清单。
  (if (or (not h) (< h 1e-6)) (setq h 2.5))
  (if (and p *cadtr-mark-review* (setq space (cadtr:layout-ed ed))
           (/= 1 (cadtr:val 60 ed 0)) (cadtr:plot-layer-p space)
           (setq mark (cadtr:bounded-mark ed space p h rid)) (cadtr:marker-layer))
    (progn
      (setq a (cadtr:add-marker space "CIRCLE" (list '(100 . "AcDbCircle")
                (cons 10 (car mark)) (cons 40 (cadr mark))) rid))
      (if a
        (progn
          (setq i 1 ok T made (list a))
          (while (and ok (<= i (strlen rid)))
            (setq b (vl-catch-all-apply 'cadtr:add-marker
                      (list space "LWPOLYLINE" (cadtr:review-glyph rid i mark) rid)))
            (if (and b (not (vl-catch-all-error-p b)))
              (setq a (strcat a "," b) made (cons b made) i (1+ i))
              (setq ok nil)))
          (if ok a (progn (foreach b made (cadtr:erase-marker (handent b))) nil)))))))

(defun cadtr:clear-review (layer / ss)
  (if (tblsearch "APPID" "CADTR_REVIEW_V1")
    (setq ss (ssget "_X" '((0 . "CIRCLE,TEXT,LWPOLYLINE") (-3 ("CADTR_REVIEW_V1"))))))
  (cadtr:clear-selection ss layer))

(defun cadtr:clear-selection (ss layer / i n e r)
  (setq n 0 cadtr:clear-failed 0)
  (if ss
    (progn
      (setq i 0)
      (repeat (sslength ss)
        (setq e (ssname ss (float i)) i (1+ i))
        (if (and (cadtr:marker-p e)
                 (or (= layer "") (= (strcase layer) (strcase (cdr (assoc 8 (entget e)))))))
          (progn
            (setq r (vl-catch-all-apply 'cadtr:erase-marker (list e)))
            (if (and (not (vl-catch-all-error-p r)) (not (entget e)))
              (setq n (1+ n))
              (setq cadtr:clear-failed (1+ cadtr:clear-failed))))))))
  n)

;; 只对明确列入本次清单的原始校对对象生效。ssadd 自动按图元去重。
;; 未找到、已被删除、同层人工图形或复制品均不计数，便于清理后重开复检。
(defun cadtr:review-list (input output erase / f out ss line e n bad)
  (if (setq f (open input "r"))
    (progn
      (setq ss (ssadd) bad 0)
      (while (setq line (read-line f))
        (setq line (vl-string-trim " \t\r\n" line))
        (cond
          ((= line ""))
          ((or (> (strlen line) 16) (wcmatch line "*[~0-9A-F]*"))
           (setq bad (1+ bad)))
          ((and (setq e (handent line)) (cadtr:marker-p e)) (ssadd e ss))))
      (close f)
      (if (setq out (open output "w"))
        (progn
          (setq cadtr:clear-failed 0 n (if erase (cadtr:clear-selection ss "") (sslength ss)))
          (write-line (strcat (if erase "CLEAN" "COUNT") cadtr:sep (itoa n) cadtr:sep
                              (itoa (+ bad cadtr:clear-failed))) out)
          (write-line "#END" out)
          (close out)
          (princ (strcat "\n>>>CADTR " (if erase "CLEARED " "COUNTED ") (itoa n)
                         " FAILED " (itoa (+ bad cadtr:clear-failed)) "<<<"))))))
  (princ))

(defun cadtr:clear-review-list (input output) (cadtr:review-list input output T))
(defun cadtr:count-review-list (input output) (cadtr:review-list input output nil))

(defun cadtr:clear-review-file (path / f n)
  (if (setq f (open path "w"))
    (progn
      (setq n (cadtr:clear-review ""))
      (write-line (strcat "CLEAN" cadtr:sep (itoa n) cadtr:sep (itoa cadtr:clear-failed)) f)
      (write-line "#END" f)
      (close f)
      (princ (strcat "\n>>>CADTR CLEARED " (itoa n) " FAILED " (itoa cadtr:clear-failed) "<<<"))))
  (princ))

(defun c:CADTRCLEAR (/ n)
  (setq n (cadtr:clear-review ""))
  (princ (strcat "\nCADTrans cleared " (itoa n) ", failed " (itoa cadtr:clear-failed)))
  (princ))

(defun cadtr:anchor (ed / typ p)
  (setq typ (cdr (assoc 0 ed)))
  (cond
    ((member typ '("TEXT" "ATTRIB" "ATTDEF")) (setq p (cadtr:text-ins ed)))
    ((= typ "DIMENSION") (setq p (cdr (assoc 11 ed))))
    ((= typ "MTEXT") (setq p (cdr (assoc 10 ed))))
    ((member typ '("MULTILEADER" "MLEADER")) (setq p (cdr (assoc 12 ed)))))
  (if (and p (member typ '("TEXT" "ATTRIB" "ATTDEF" "DIMENSION")) (assoc 210 ed))
    (trans p (cdr (assoc 210 ed)) 0)
    p))

(defun cadtr:height (ed)
  (if (member (cdr (assoc 0 ed)) '("TEXT" "MTEXT" "ATTRIB" "ATTDEF"))
    (cdr (assoc 40 ed))))

(defun cadtr:num (n) (if (numberp n) (rtos n 2 8) ""))

(defun cadtr:report (h ed / e final num rid p marks)
  (if cadtr:review-file
    (progn
      (if (/= h cadtr:last-h)
        (write-line (strcat "MAP" cadtr:sep h cadtr:sep cadtr:last-h) cadtr:review-file))
      (if cadtr:reason
        (progn
          (setq e (handent cadtr:last-h) final (if e (entget e))
                cadtr:review-n (1+ cadtr:review-n) num (itoa cadtr:review-n)
                rid (strcat "R" (cond ((= 1 (strlen num)) "00") ((= 2 (strlen num)) "0") ("")) num)
                p (cadtr:anchor (if final final ed))
                marks (vl-catch-all-apply 'cadtr:mark (list final p (cadtr:height final) rid)))
          (if (vl-catch-all-error-p marks) (setq marks nil))
          (write-line (strcat "REVIEW" cadtr:sep h cadtr:sep cadtr:last-h cadtr:sep rid cadtr:sep cadtr:reason
                       cadtr:sep (cadtr:num (car p)) cadtr:sep (cadtr:num (cadr p))
                       cadtr:sep (cadtr:num (cadtr:height ed)) cadtr:sep (cadtr:num (cadtr:height final))
                       cadtr:sep (if marks cadtr:rlayer "-") cadtr:sep (if marks marks "-"))
                      cadtr:review-file))))))

;; 只有同一台 AutoCAD 里可选的只读组件能核对引线、插入块、表格等
;; 所有成品对象的实际包围框。没有可靠证据时仍报告原来的原因。
(setq *cadtr-clearance* nil)

(defun cadtr:clearance-query (ids)
  (if (findfile *cadtr-clearance*)
    (progn
      (if (not (car (atoms-family 1 '("CADTRCLEARANCE"))))
        (command "_.NETLOAD" *cadtr-clearance*))
      (CADTRCLEARANCE ids))))

(defun cadtr:offer-review (h ed mode / candidate)
  (if cadtr:review-file
    (progn
      ;; 仅对没有可信闭合边界且实测变长的普通正交文字做二次判断。
      ;; 越界、斜排、样式异常、属性与块定义里的文字不走这条路径。
      (setq candidate (and cadtr:open-only *cadtr-clearance* mode (= "smart" (substr mode 1 5))
                       (member cadtr:reason '("ROTATED" "NO_BOUNDS"))
                       (member (cdr (assoc 0 ed)) '("TEXT" "MTEXT")) (assoc 410 ed)
                       (not (assoc 102 ed)) (not (assoc 101 ed)) (equal h cadtr:last-h)))
      (if candidate (setq cadtr:pending-ids (cons h cadtr:pending-ids)))
      (if (and cadtr:pending-ids cadtr:reason)
        ;; 首个候选点之后暂存编号所需数据，保持原始顺序。标记在复核后生成。
        (setq cadtr:pending-reports
              (cons (list h cadtr:last-h cadtr:reason
                          (if candidate (list (assoc 0 ed) (assoc 40 ed)) ed)
                          candidate)
                    cadtr:pending-reports))
        (cadtr:report h ed)))))

(defun cadtr:finish-review (/ ids bits n item)
  (if cadtr:pending-ids
    (progn
      (setq ids (reverse cadtr:pending-ids)
            bits (vl-catch-all-apply 'cadtr:clearance-query (list ids)) n 3)
      (if (not (and (= (type bits) 'STR) (= "C1:" (substr bits 1 3))
                    (= (strlen bits) (+ 3 (length ids)))
                    (= "" (vl-string-trim "01" (substr bits 4)))))
        (setq bits nil))
      (foreach item (reverse cadtr:pending-reports)
        (setq cadtr:last-h (nth 1 item) cadtr:reason (nth 2 item))
        (if (and (nth 4 item) bits (= "1" (substr bits (setq n (1+ n)) 1)))
          (setq cadtr:reason nil))
        (cadtr:report (car item) (nth 3 item))))))

;; Go 仅给出备选断点（第 k 个空格）。是否换行以当前 DWG 量出的尺寸为准。
(defun cadtr:wrap-at (s k / i p)
  (setq i 0)
  (while (and (> k 0) (setq p (vl-string-search " " s i)))
    (setq i (1+ p) k (1- k)))
  (if (and (= 0 k) p (> p 0) (< (1+ p) (strlen s)))
    (strcat (substr s 1 p) "\\P" (substr s (+ 2 p)))))

(defun cadtr:wrap-option (s mode)
  (if (= "smart:H" (substr mode 1 7))
    (cadtr:decode (substr mode 8))
    (cadtr:wrap-at s (atoi (substr mode 7)))))

(defun cadtr:fit-ratio (w h maxw maxh)
  (if (and w h (> w 1e-6) (> h 1e-6))
    (min 1.0 (/ maxw w) (/ maxh h))
    0.0))

(defun cadtr:measured-mtext (e)
  ;; AutoCAD 2024 Core Console 在 entmod 后首次 entget 仍可能返回旧 42/43。
  ;; 首读触发重算，复读获取实际尺寸，不依赖当前视口或全图 REGEN。
  (entget e)
  (entget e))

(defun cadtr:fit-mtext (e h maxw maxh / ed ratio)
  ;; DXF 42 / 43 是实际宽高，只读。改字高后必须再量一次，局部格式可能定高。
  (setq ed (cadtr:measured-mtext e)
        ratio (cadtr:fit-ratio (cdr (assoc 42 ed)) (cdr (assoc 43 ed)) maxw maxh))
  (if (and (> ratio 0.0) (< ratio 1.0))
    (progn
      (entmod (cadtr:put 40 (* h (max 0.85 (* 0.997 ratio))) ed))
      (setq ed (cadtr:measured-mtext e)
            ratio (cadtr:fit-ratio (cdr (assoc 42 ed)) (cdr (assoc 43 ed)) maxw maxh))))
  (>= ratio 0.99999))

(defun cadtr:safe-convert (e ed / style)
  ;; 不能把带扩展信息、关联、注释比例、特殊平面或斜角的文字替换成另一个对象。
  (and (= (cdr (assoc 0 ed)) "TEXT") (assoc 410 ed) (cadtr:in-model-p ed)
       (member (cadtr:val 72 ed 0) '(0 1 2))
       (not (assoc 102 ed)) (not (assoc -3 (entget e '("*"))))
       (equal 0.0 (cadtr:val 39 ed 0.0) 1e-6) (equal 0.0 (cadtr:val 51 ed 0.0) 1e-6)
       (setq style (tblsearch "STYLE" (cadtr:val 7 ed "Standard")))
       (= 0 (logand 4 (cadtr:val 70 style 0)))))

(defun cadtr:try-wrap (e ed s ins xalign cy h maxw maxh / width p mt key new ok q dir)
  (setq q (cadtr:quarter ed) width (cadtr:val 41 ed 1.0)
        p (cadtr:turn-point (list (car ins) cy (cond ((caddr ins)) (0.0))) (- 4 q))
        dir (cadtr:turn-point '(1.0 0.0 0.0) (- 4 q)))
  (if (not (equal width 1.0 1e-6))
    (setq s (strcat "{\\W" (rtos width 2 6) ";" s "}")))
  (setq mt (list '(0 . "MTEXT") '(100 . "AcDbEntity") (cons 67 0) (assoc 410 ed)))
  (foreach key '(8 6 62 420 430 440 370 48 60)
    (if (assoc key ed) (setq mt (append mt (list (assoc key ed))))))
  (setq mt (append mt (list '(100 . "AcDbMText") (cons 10 p) (cons 40 h)
                      '(41 . 0.0) (cons 71 (+ 4 xalign)) '(44 . 0.90)
                      (cons 7 (cadtr:val 7 ed "Standard")) (cons 11 dir) (cons 1 s))))
  (if (setq new (entmakex mt))
    (progn
      (setq ok (vl-catch-all-apply 'cadtr:fit-mtext (list new h maxw maxh)))
      (if (and ok (not (vl-catch-all-error-p ok)) (equal (assoc 330 ed) (assoc 330 (entget new)))
               (equal q (cadtr:quarter (entget new)))
               (equal s (cadtr:mtext (entget new))) (entdel e) (not (entget e)))
        (progn (setq cadtr:last-h (cdr (assoc 5 (entget new)))) T)
        (progn (entdel new) nil)))))

(defun cadtr:grown (old new h)
  (and (> new (+ old (* 0.45 h))) (> new (* 1.22 old))))

(defun cadtr:vert-style (ed / sty)
  (and (setq sty (tblsearch "STYLE" (cadtr:val 7 ed "Standard")))
       (/= 0 (logand 4 (cadtr:val 70 sty 0)))))

(defun cadtr:outside (box frame h / tol)
  ;; 实测范围含基点偏移与字母下降部。校验四边，不能只看总宽高。
  (setq tol (* 0.01 h))
  (or (not box)
      (< (car box) (- (car frame) tol)) (> (cadr box) (+ (cadr frame) tol))
      (< (nth 2 box) (- (nth 2 frame) tol)) (> (nth 3 box) (+ (nth 3 frame) tol))))

(defun cadtr:exceeds (ed frame)
  (cadtr:outside (cadtr:local-ink ed (cadtr:quarter ed)) frame (cadtr:val 40 ed 0.0)))

;; 对格内的斜接线和端子圆逐段复核。记录为左、下、上、右、斜率符号（0 表示圆）。
;; 先判两轴投影，再判线段法向投影或圆心到文字矩形的最远/最近距离。
;; 大圆围住整段字、斜线只擦过外包框的空白角，都不能直接算作压字。
(defun cadtr:crosses (item box / x0 y0 y1 x1 sign l r b a dx dy u v)
  (setq x0 (car item) y0 (cadr item) y1 (caddr item) x1 (nth 3 item) sign (nth 4 item)
        l (car box) r (cadr box) b (nth 2 box) a (nth 3 box))
  (and (<= x0 r) (>= x1 l) (<= y0 a) (>= y1 b)
       (if (= sign 0)
         (progn
           (setq u (* 0.5 (- x1 x0)) x0 (+ x0 u) y0 (+ y0 u) v (* u u)
                 dx (max 0.0 (- l x0) (- x0 r)) dy (max 0.0 (- b y0) (- y0 a)))
           (and (<= (+ (* dx dx) (* dy dy)) v)
                (setq dx (max (- x0 l) (- r x0)) dy (max (- y0 b) (- a y0)))
                (>= (+ (* dx dx) (* dy dy)) v)))
         (progn
           (setq dx (- x1 x0) dy (* sign (- y1 y0)) y0 (if (< sign 0) y1 y0)
                 u (* (- l x0) dy) v (* (- r x0) dy))
           (and (<= (* (- b y0) dx) (max u v)) (>= (* (- a y0) dx) (min u v)))))))

(defun cadtr:inset (box d)
  (list (+ (car box) d) (- (cadr box) d) (+ (nth 2 box) d) (- (nth 3 box) d)))

(defun cadtr:new-crossing (tree orig box d / item old)
  (and tree (>= (nth 5 tree) (car box))
       (<= (nth 3 tree) (nth 3 box)) (>= (nth 4 tree) (nth 2 box))
       (setq item (car tree))
       ;; 只有实际触碰新文字的符号才需复测原字框。
       (or (and (cadtr:crosses item box) (setq old (cadtr:note-box orig))
                (not (cadtr:crosses item (cadtr:inset old (- d)))))
           (cadtr:new-crossing (cadr tree) orig box d)
           (and (<= (car item) (cadr box)) (cadtr:new-crossing (caddr tree) orig box d)))))

;; 只报翻译后新增的交叠。原来已有的引线接触保留，字高的 2% 用于过滤边缘相切。
(defun cadtr:check-cell (orig after frame / q box d tree cadtr:last-layer cadtr:printable)
  (setq q (cadtr:quarter after) box (cadtr:local-ink after q))
  (cond
    ((cadtr:outside box frame (cadtr:val 40 after 0.0)) (setq cadtr:reason "OVERFLOW"))
    ((and (not cadtr:reason) (setq tree (nth 4 frame))
          (member (cdr (assoc 0 orig)) '("TEXT" "MTEXT")) (/= 1 (cadtr:val 60 orig 0))
          (setq d (* 0.02 (cadtr:val 40 orig 0.0)) box (cadtr:inset (cadtr:turn-box box (- 4 q)) d))
          (< (car box) (cadr box)) (< (nth 2 box) (nth 3 box))
          (cadtr:new-crossing tree orig box d) (cadtr:plot-layer-p orig))
     (setq cadtr:reason "OVERLAP"))))

(defun cadtr:write-single (e orig ed frame / after ha h w hratio wratio)
  (if (entmod ed)
    (progn
      (setq ha (cadtr:val 72 orig 0) h (cadtr:val 40 orig 0.0) w (cadtr:val 41 orig 1.0))
      (cond
        ;; Align/Fit 只改内容也会由 AutoCAD 自动重算比例。两端约束只有在
        ;; 实测越过可读范围时才解除，仍是原句柄的 TEXT，保留基点和旋转角。
        ((and (= "TEXT" (cdr (assoc 0 orig))) (member ha '(3 5)) (> h 0.0) (> w 0.0))
         (setq after (entget e)
               hratio (/ (cadtr:val 40 after h) h) wratio (/ (cadtr:val 41 after w) w))
         (if (or (< hratio 0.85) (< wratio 0.85) (> hratio 1.15) (> wratio 1.15))
           (progn
             (setq cadtr:reason "ALIGN" ed (cadtr:put 72 0 ed))
             (if (or (< hratio 0.85) (< wratio 0.85))
               (setq ed (cadtr:put 40 (* 0.85 h) (cadtr:put 41 (* 0.85 w) ed))))
             (if (entmod ed) T (progn (entmod orig) nil)))
           T))
        (T
         (if frame (cadtr:check-cell orig (entget e) frame))
         T)))))

(defun cadtr:smart-single (e orig ed s mode / typ key ins ha va h w oldw neww p x y cx cy frame pad maxw maxh wf hf q lines wrapped)
  (setq typ (cdr (assoc 0 ed)) key (if (= typ "ATTDEF") 2 1)
        ins (cadtr:text-ins orig) ha (cadtr:val 72 ed 0) va (cadtr:valign ed)
        h (cadtr:val 40 ed 0.0) w (cadtr:val 41 ed 1.0)
        oldw (cadtr:tb-width orig) ed (cadtr:put key s ed) neww (cadtr:tb-width ed))
  ;; 72=4 是单点正中对齐，可利用对齐点核算四边余量，保留原对齐方式。
  (if (= ha 4) (setq ha 1 va 2))
  (cond
    ((or (not ins) (not oldw) (not neww) (<= h 1e-6))
     (setq cadtr:reason "NO_BOUNDS"))
    ((or (not (setq q (cadtr:quarter orig))) (cadtr:vert-style orig)
         (and (/= 0 q) (not (and mode (= "smart" (substr mode 1 5))))))
     (if (cadtr:grown oldw neww h) (setq cadtr:reason "ROTATED")))
    ((not (member ha '(0 1 2)))
     ;; 对齐/布满的 TEXT 依赖两个定义点，不能再改比例或转 MTEXT。
     (if (and (not (and (= typ "TEXT") (member ha '(3 5)))) (cadtr:grown oldw neww h))
       (setq cadtr:reason "FORMAT")))
    (T
     (setq ins (cadtr:turn-point ins q) x (car ins) y (cadr ins)
           p (cadtr:turn-point (cdr (assoc 10 orig)) q)
           cx (+ (car p) (* 0.5 oldw)) cy (+ (cadr p) (* 0.5 h))
           frame (cadtr:frame orig cx cy h) pad (* 0.12 h))
     (if frame
       (progn
         (setq maxw (cadtr:room-x frame x ha pad)
               maxh (cadtr:room-y frame y (cond ((= va 2) 1) ((= va 3) 0) (T 2)) pad))
         ;; 短译文不必为了理想留白再压缩。若原有边距较小，先试放再量实框。
         (if (and (or (> neww maxw) (> h maxh))
                  (<= neww (- (cadr frame) (car frame))) (<= h (- (nth 3 frame) (nth 2 frame)))
                  (entmod ed) (not (cadtr:exceeds (entget e) frame)))
           (setq maxw (max maxw neww) maxh (max maxh h)))
         (if (and (> (* 0.92 neww) maxw) (> maxw 0.0)
                  (>= (- (nth 3 frame) (nth 2 frame) (* 2 pad)) (* h 2.10))
                  (= (substr mode 1 6) "smart:") (< (strlen s) 220)
                  (setq lines (cadtr:wrap-option s mode))
                  (cadtr:safe-convert e orig))
           (setq wrapped (cadtr:try-wrap e ed lines ins ha (/ (+ (nth 2 frame) (nth 3 frame)) 2.0)
                                         h maxw (- (nth 3 frame) (nth 2 frame) (* 2 pad)))))
         (if (not wrapped)
           (progn
             ;; 只在确定有边界时调整尺寸。字宽和字高下限都按原值计算。
             (setq wf (max 0.85 (min 1.0 (/ maxw neww)))
                   hf (max 0.85 (cadtr:fit-ratio (* wf neww) h maxw maxh)))
             (if (< wf 1.0) (setq ed (cadtr:put 41 (* w wf) ed)))
             (if (< hf 1.0) (setq ed (cadtr:put 40 (* h hf) ed))))))
       (if (cadtr:grown oldw neww h)
         (setq cadtr:open-only (not cadtr:reason)
               cadtr:reason (cond ((/= 0 q) "ROTATED")
                                   ((member typ '("ATTRIB" "ATTDEF")) "ATTRIBUTE") (T "NO_BOUNDS")))))))
  (if wrapped
    (progn (cadtr:check-cell orig (entget (handent cadtr:last-h)) frame) T)
    (cadtr:write-single e orig ed frame)))

(defun cadtr:smart-mtext (e orig ed s mode / h w a ha va p x y oldw oldh cx cy frame maxw maxh pad after lines q)
  (setq h (cadtr:val 40 orig 0.0) w (cadtr:val 41 orig 0.0)
        oldw (cadtr:val 42 orig 0.0) oldh (cadtr:val 43 orig 0.0)
        a (1- (cadtr:val 71 orig 1)) ha (rem a 3) va (fix (/ a 3))
        p (cdr (assoc 10 orig)) x (car p) y (cadr p) pad (* h 0.12))
  (cond
    ((or (not p) (<= h 1e-6) (<= oldw 0) (<= oldh 0)) (setq cadtr:reason "NO_BOUNDS"))
    ((or (not (setq q (cadtr:quarter orig))) (cadtr:vert-style orig)
         (and (/= 0 q) (not (and mode (= "smart" (substr mode 1 5))))))
     (setq cadtr:reason "ROTATED"))
    ((or (assoc 75 orig) (assoc 101 orig) (< a 0) (> a 8)) (setq cadtr:reason "FORMAT"))
    (T
     (setq p (cadtr:turn-point p q) x (car p) y (cadr p)
           cx (+ x (* 0.5 (- 1 ha) oldw)) cy (- y (* 0.5 (- 1 va) oldh))
           frame (cadtr:frame orig cx cy h))
     (if frame
       (setq maxw (cadtr:room-x frame x ha pad) maxh (cadtr:room-y frame y va pad)))))
  ;; 先保留原有字高、列宽、对齐与内联样式。已指定行宽的 MTEXT 由 AutoCAD 原生排段。
  (if (cadtr:setm ed s)
    (progn
      (setq after (cadtr:measured-mtext e))
      (if frame
        (if (cadtr:exceeds after frame)
          (progn
            ;; 无固定列宽且有足够行高的文字才尝试明确的词间换行。
            (if (and (assoc 410 orig) (<= w 1e-6) (> (cadtr:val 42 after 0.0) maxw)
                     (> maxh (* 2.1 h)) (= (substr mode 1 6) "smart:")
                     (setq lines (cadtr:wrap-option s mode))
                     (cadtr:setm after lines)
                     (not (cadtr:fit-mtext e h maxw maxh)))
              (cadtr:setm ed s))
            (cadtr:fit-mtext e h maxw maxh)
            (cadtr:check-cell orig (entget e) frame))
          (if (nth 4 frame) (cadtr:check-cell orig after frame)))
        (cond
          ((or (cadtr:grown oldw (cadtr:val 42 after 0.0) h)
               (cadtr:grown oldh (cadtr:val 43 after 0.0) h))
           (if (not cadtr:reason)
             (setq cadtr:open-only T cadtr:reason (if (and q (/= 0 q)) "ROTATED" "NO_BOUNDS"))))
          ((= cadtr:reason "ROTATED") (setq cadtr:reason nil))))
      T)))

;; 块定义中的属性标记是属性键。*D、*T 是标注和原生表格自动生成的显示缓存。
;; 即使收到旧提取结果，也不能直接回写这些对象。
(defun cadtr:protected (ed / owner name)
  (or (= "CADTR_ORIGINAL" (strcase (cadtr:val 8 ed "")))
      (and (= "ATTDEF" (cdr (assoc 0 ed))) (not (assoc 410 ed)))
      (and (not (assoc 410 ed)) (setq owner (cdr (assoc 330 ed)))
           (setq name (cdr (assoc 2 (entget owner)))) (cadtr:display-block name))
      (and (wcmatch (strcase (cadtr:val 8 ed "")) "CADTR_REVIEW_*") (cadtr:marker-p (cdr (assoc -1 ed))))))

(setq *cadtr-zh-font* nil)
;; Only translated objects can use this duplicate style. Changing a shared
;; STYLE record could affect the title, symbols or unchanged terminal IDs.
(defun cadtr:zh-style (ed / nm sty rec font key existing)
  (setq nm (cadtr:val 7 ed "Standard") sty (tblobjname "STYLE" nm)
        rec (if sty (entget sty)) font (cadtr:val 3 rec ""))
  (if (and rec *cadtr-zh-font* (/= font "") (= "" (cadtr:val 4 rec ""))
           (not (wcmatch (strcase font) "*.TTF,*.TTC,*.OTF"))
           (= 0 (logand (cadtr:val 70 rec 0) 21)))
    (progn
      (setq key (strcat "CADTR_ZH_" (cdr (assoc 5 rec))) existing (tblsearch "STYLE" key))
      (cond
        ((and existing (= (strcase font) (strcase (cadtr:val 3 existing "")))
             (= "GBCBIG.SHX" (strcase (cadtr:val 4 existing ""))))
          (cadtr:put 7 key ed))
        ((and (not existing)
          (entmake (list '(0 . "STYLE") '(100 . "AcDbSymbolTableRecord") '(100 . "AcDbTextStyleTableRecord")
                     (cons 2 key) '(70 . 0) (cons 40 (cadtr:val 40 rec 0.0))
                     (cons 41 (cadtr:val 41 rec 1.0)) (cons 50 (cadtr:val 50 rec 0.0))
                     (cons 71 (cadtr:val 71 rec 0)) (cons 42 (cadtr:val 42 rec 2.5))
                     (cons 3 font) '(4 . "gbcbig.shx"))))
         (cadtr:put 7 key ed))
        (T (setq cadtr:reason "FORMAT") ed)))
    ed))

(defun cadtr:set (e s wf bkp hf mode / ed orig typ old smart)
  (setq ed (entget e) orig ed typ (cdr (assoc 0 ed)) old (cadtr:get-text ed typ)
        smart (and mode (= "smart" (substr mode 1 5))))
  (cond
    ((= typ "ACAD_TABLE") (setq cadtr:reason "TABLE") nil)
    ((or (not ed) (not old) (= s "") (cadtr:protected ed)) (setq cadtr:reason "UNSUPPORTED") nil)
    ;; 字段和嵌套的多行属性不能当普通字符串改写。
    ((or (vl-string-search "%<" old) (vl-string-search "%<" s)
         (and (assoc 360 ed) (dictsearch (cdr (assoc 360 ed)) "ACAD_FIELD")))
     (setq cadtr:reason "FORMAT") nil)
    ((and (member typ '("ATTRIB" "ATTDEF"))
          (or (assoc 101 ed) (member '(100 . "AcDbMText") ed)))
     (setq cadtr:reason "ATTRIBUTE") nil)
    ((= typ "DIMENSION")
     ;; 40 在标注中可能是引线长度，不是字高。保留 <> 测量值占位符和所有标注几何。
     (if smart (setq cadtr:reason "DIMENSION"))
     (if (= (length (cadtr:split old "<>")) (length (cadtr:split s "<>")))
       (entmod (cadtr:put 1 s ed))
       (progn (setq cadtr:reason "DIMENSION") nil)))
    ((member typ '("MULTILEADER" "MLEADER"))
     (if smart (setq cadtr:reason "LEADER"))
     (entmod (cadtr:put 304 s ed)))
    ;; 旧方案同样不能把旋转、镜像或竖排的文字转为横排、换锚点。
    ((and (not smart) (cadtr:flat orig) (not (cadtr:vert-style orig))
          (not (and (= typ "MTEXT") (= 3 (cadtr:val 72 orig 5)))))
     (cadtr:legacy-set e s wf bkp hf mode))
    ((and (= old s) (not cadtr:ustyle)) T)
    (T
     (if (= bkp "1") (cadtr:backup-ent ed))
     (if (and cadtr:ustyle (not (cadtr:vert-style orig))) (setq ed (cadtr:put 7 cadtr:ustyle ed)))
     (if (and smart *cadtr-zh-font* (not (cadtr:vert-style orig)))
       (setq ed (cadtr:zh-style ed)))
     (cond
       ((= typ "MTEXT") (cadtr:smart-mtext e orig ed s mode))
       ((member typ '("TEXT" "ATTRIB" "ATTDEF"))
        (cadtr:smart-single e orig ed (cadtr:strip-p s) mode))
       (T (setq cadtr:reason "UNSUPPORTED") nil)))))

;; 始终按清单中的句柄回写。不能只凭“文字一样”二次覆盖被排除项或其它译文。
;; RESULT 末列保留旧协议的 swept 计数；逐句柄复检由重提取结果和 MAP 对照完成。
(defun cadtr:replace (inp logp / f lg line parts hnd txt wf bkp hf mode e ed r ok fail n bkpDone
                      cadtr:grids cadtr:review-file cadtr:review-n cadtr:rlayer cadtr:last-h cadtr:reason
                      cadtr:open-only cadtr:pending-ids cadtr:pending-reports)
  (setq cadtr:uni (cadtr:uni-p) ok 0 fail 0 n 0 cadtr:review-n 0)
  (setq f (open inp "r") lg (open logp "w"))
  (if (and *cadtr-review-path* (/= *cadtr-review-path* ""))
    (setq cadtr:review-file (open *cadtr-review-path* "w")))
  (while (setq line (read-line f))
    (setq parts (cadtr:split line cadtr:sep))
    (if (>= (length parts) 2)
      (progn
        (setq hnd (nth 0 parts) txt (cadtr:decode (nth 1 parts))
              wf (nth 2 parts) bkp (nth 3 parts) hf (nth 4 parts) mode (nth 5 parts)
              n (1+ n) cadtr:last-h hnd cadtr:reason nil cadtr:open-only nil)
        (if (and (= bkp "1") (not bkpDone))
          (progn (cadtr:ensure-bklayer) (setq bkpDone T)))
        (setq e (handent hnd) ed (if e (entget e))
              r (if ed (vl-catch-all-apply 'cadtr:set (list e txt wf bkp hf mode))))
        (if (and r (not (vl-catch-all-error-p r)))
          (setq ok (1+ ok))
          (progn
            (if (or (not cadtr:reason) (vl-catch-all-error-p r))
              (setq cadtr:reason "WRITE_FAILED"))
            (setq fail (1+ fail))
            (write-line (strcat "FAIL" cadtr:sep hnd) lg)))
        (cadtr:offer-review hnd ed mode))))
  (close f)
  (cadtr:finish-review)
  (if cadtr:review-file
    (progn (write-line "#END" cadtr:review-file) (close cadtr:review-file)))
  (write-line (strcat "RESULT" cadtr:sep (itoa n) cadtr:sep (itoa ok) cadtr:sep (itoa fail)
                      cadtr:sep (if cadtr:uni "uni" "ansi") cadtr:sep "0") lg)
  (close lg)
  (princ (strcat "\n>>>CADTR REPL TOTAL=" (itoa n) " OK=" (itoa ok) " FAIL=" (itoa fail) " SWEPT=0<<<"))
  (princ))

(defun cadtr:fixfonts ()
  (if (not *cadtr-keep-style*) (cadtr:legacy-fixfonts))
  (princ))

(defun cadtr:enfonts ()
  (if (not *cadtr-keep-style*) (cadtr:legacy-enfonts))
  (princ))

;; 英译中：SHX 字体但没有大字体的样式，补 gbcbig.shx，否则中文显示成 ???
(defun cadtr:legacy-fixfonts (/ t1 nm ed fnt big n)
  (setq n 0 t1 (tblnext "STYLE" T))
  (while t1
    (setq nm (cdr (assoc 2 t1)) fnt (strcase (cond ((cdr (assoc 3 t1))) (""))) big (cond ((cdr (assoc 4 t1))) ("")))
    (if (and (/= nm "") (/= fnt "") (not (wcmatch fnt "*.TTF,*.TTC,*.OTF")) (= big ""))
      (progn
        (setq ed (entget (tblobjname "STYLE" nm)))
        (if (assoc 4 ed)
          (setq ed (subst (cons 4 "gbcbig.shx") (assoc 4 ed) ed))
          (setq ed (append ed (list (cons 4 "gbcbig.shx")))))
        (if (entmod ed) (setq n (1+ n)))))
    (setq t1 (tblnext "STYLE")))
  (princ (strcat "\n>>>CADTR FIXFONTS " (itoa n) "<<<"))
  (princ))

;; 中译英：中文 TrueType（宋体/仿宋/黑体/楷体/雅黑…）里的英文字母又窄又像打字机，
;; txt.shx 的英文也很粗糙。天正 tssdeng.shx、simplex、gbenor 等英文本来就好看，不动。
;; 把这类样式统一换成国标工程字 gbenor.shx + 大字体 gbcbig.shx（没装 gbenor 时用 simplex.shx），
;; 没翻译的中文仍由 gbcbig 正常显示。字宽系数、倾角等其它参数不动。
;; 必须在 cadtr:replace 之前调用，这样排版时 textbox 量的就是新字体的真实宽度。
(defun cadtr:legacy-enfonts (/ en big t1 nm ed xd fnt fam n)
  (setq en  (cond ((findfile "gbenor.shx") "gbenor.shx") ((findfile "simplex.shx") "simplex.shx"))
        big (if (findfile "gbcbig.shx") "gbcbig.shx")
        n   0)
  (if (and en big)
    (progn
      (setq t1 (tblnext "STYLE" T))
      (while t1
        (setq nm  (cdr (assoc 2 t1))
              fnt (strcase (cond ((cdr (assoc 3 t1))) (""))))
        (if (and nm (/= nm "") (= 0 (logand (cond ((cdr (assoc 70 t1))) (0)) 1)))
          (progn
            (setq ed  (entget (tblobjname "STYLE" nm) '("ACAD"))
                  xd  (cdr (assoc "ACAD" (cdr (assoc -3 ed))))
                  fam (strcase (cond ((cdr (assoc 1000 xd))) (""))))
            (if (or (wcmatch fnt "SIMSUN*,NSIMSUN*,SIMFANG*,SIMHEI*,SIMKAI*,MSYH*,MSYAHEI*,DENG*,STSONG*,STFANGSO*,STKAITI*,STXIHEI*,FZ*,*GB2312*,TXT,TXT.SHX")
                    (wcmatch fam "SIMSUN*,NSIMSUN*,SIMHEI*,FANGSONG*,KAITI*,MICROSOFT YAHEI*,DENGXIAN*,STSONG*,STFANGSONG*,STKAITI*,STXIHEI*,FZ*,*GB2312*"))
              (progn
                (setq ed (entget (tblobjname "STYLE" nm)))
                (setq ed (subst (cons 3 en) (assoc 3 ed) ed))
                (if (assoc 4 ed)
                  (setq ed (subst (cons 4 big) (assoc 4 ed) ed))
                  (setq ed (append ed (list (cons 4 big)))))
                ;; 去掉 TrueType 字体族扩展数据，否则 AutoCAD 仍按 TTF 显示
                (if xd (setq ed (append ed (list (list -3 (list "ACAD"))))))
                (if (entmod ed) (setq n (1+ n)))))))
        (setq t1 (tblnext "STYLE")))))
  (princ (strcat "\n>>>CADTR ENFONTS " (itoa n) " " (cond (en) ("none")) "<<<"))
  (princ))

;; 中文译成英语以外的语言（越南语、泰语、俄语、法语…）：
;; SHX 工程字（gbenor、txt、tssdeng）没有越南语声调字母、泰文、西里尔字母，写进去会变成问号。
;; 这里建一个用 TrueType 字体的样式 nm（例如 CADTR_VI → arial.ttf），cadtr:set 会把被翻译的
;; 文字逐个改用它；没被翻译的文字（例如残留中文）保持原样式，中文照样能显示。
;; 找不到字体文件时不建样式，保持原样，并在日志里写 none。
(setq cadtr:ustyle nil)
(defun cadtr:unifont (font nm / fp)
  (setq cadtr:ustyle nil
        fp (cond ((findfile font))
                 ((and (getenv "WINDIR") (findfile (strcat (getenv "WINDIR") "\\Fonts\\" font))))))
  (if fp
    (progn
      (if (not (tblsearch "STYLE" nm))
        (entmake (list '(0 . "STYLE") '(100 . "AcDbSymbolTableRecord") '(100 . "AcDbTextStyleTableRecord")
                       (cons 2 nm) '(70 . 0) '(40 . 0.0) '(41 . 1.0) '(50 . 0.0) '(71 . 0) '(42 . 2.5)
                       (cons 3 font) '(4 . ""))))
      (if (tblsearch "STYLE" nm) (setq cadtr:ustyle nm))))
  (princ (strcat "\n>>>CADTR UNIFONT " (cond (cadtr:ustyle) ("none")) " " font "<<<"))
  (princ))

(princ "\n>>>CADTR LOADED<<<")
(princ)
